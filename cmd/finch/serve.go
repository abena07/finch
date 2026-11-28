package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abena07/finch/internal/alerts"
	"github.com/abena07/finch/internal/awake"
	"github.com/abena07/finch/internal/creature"
	"github.com/abena07/finch/internal/dataset"
	"github.com/abena07/finch/internal/evolve"
	"github.com/abena07/finch/internal/links"
	"github.com/abena07/finch/internal/notify"
	"github.com/abena07/finch/internal/scout"
	"github.com/abena07/finch/internal/store"
	"github.com/abena07/finch/internal/teach"
	"github.com/abena07/finch/internal/web"
	sprites "github.com/superfly/sprites-go"
)

func serveCmd(ctx context.Context, args []string) (err error) {
	cfg := evolve.DefaultConfig()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "address to listen on")
	dir := fs.String("testdata", "testdata", "sample directory")
	ancestor := fs.String("ancestor", "creatures/ancestor.py", "starting parser")
	path := fs.String("db", "finch.db", "database file")
	model := fs.String("llm", "fake", "fake or claude")
	creatureName := fs.String("creature", "", "creature sprite to run parsers in")
	limit := fs.Duration("limit", 10*time.Minute, "time limit per run")
	resume := fs.Bool("resume", true, "resume unfinished runs at startup")
	scoutName := fs.String("scout", "", "sprite with internet but no secrets that opens links from texts; none means links are not checked")
	if err := fs.Parse(args); err != nil {
		return err
	}
	client, run, err := pick(*model, *creatureName, os.Getenv)
	if err != nil {
		return err
	}
	src, err := os.ReadFile(*ancestor)
	if err != nil {
		return err
	}
	st, err := store.Open(*path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var work sync.WaitGroup
	defer work.Wait() // runs end before the store closes
	defer stop()

	engine := &evolve.Engine{Store: st, Runner: run, LLM: client}
	inbox := alerts.New(st, run, awake.Hold)
	work.Go(func() { inbox.Work(ctx) })
	daily, _ := strconv.Atoi(os.Getenv("FINCH_DAILY_TOKENS"))
	allowed := func() bool {
		used, err := st.TokensSince(time.Now().Add(-24 * time.Hour))
		return err == nil && (daily <= 0 || used < daily)
	}
	teacher := &teach.Service{Store: st, LLM: client, Alerts: inbox, Dir: *dir}
	var watching sync.Mutex
	signer := notify.NewSigner(os.Getenv("FINCH_API_TOKEN"))
	notifier := &notify.Watcher{Alerts: inbox, Store: st, LLM: client, Allowed: allowed, Signer: signer, BaseURL: strings.TrimRight(os.Getenv("FINCH_URL"), "/")}
	teacher.OnRelearn = notifier.Relearn
	if to := os.Getenv("FINCH_NOTIFY"); to != "" {
		if err := notify.Valid(to); err != nil {
			return err
		}
		notifier.Send = &notify.Sender{URL: to}
	}
	inbox.OnRead = func() {
		if !watching.TryLock() { // one look at a time
			return
		}
		defer watching.Unlock()
		wctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		notifier.Check(wctx)
		teacher.Watch(wctx, allowed)
	}
	if *scoutName != "" {
		m, err := creature.NewSprite(sprites.New(os.Getenv("SPRITES_TOKEN")), *scoutName)
		if err != nil {
			return err
		}
		checker := links.New(st, &scout.Scout{M: m}, client)
		checker.Hold = awake.Hold
		checker.Allowed = allowed
		inbox.OnAdd = func(a *store.Alert) { checker.Queue(a.ID, a.Text) }
		work.Go(func() { checker.Work(ctx) })
	}
	busy := make(chan struct{}, 1)
	evolveBank := func(name string) {
		bank, err := dataset.Load(*dir, name)
		if err == nil {
			ctx, cancel := context.WithTimeout(ctx, *limit)
			defer cancel()
			var release func()
			if release, err = awake.Hold(ctx); err == nil {
				defer release()
				if _, err = engine.Evolve(ctx, bank, cfg, string(src)); err == nil {
					if err = st.Requeue(name); err == nil {
						inbox.Wake()
					}
				}
			}
		}
		if err != nil {
			log.Printf("evolve %s: %v", name, err)
		}
	}
	start := func(names ...string) error {
		select {
		case busy <- struct{}{}:
		default:
			return web.ErrBusy
		}
		work.Go(func() {
			defer func() { <-busy }()
			for _, n := range names {
				evolveBank(n)
			}
		})
		return nil
	}
	if *resume {
		runs, err := st.Runs()
		if err != nil {
			return err
		}
		var names []string
		for _, r := range runs {
			if r.Status == "running" {
				names = append(names, r.Bank)
			}
		}
		if len(names) > 0 {
			log.Printf("resuming %v", names)
			if err := start(names...); err != nil {
				return err
			}
		}
	}

	app := &web.Server{Store: st, Dir: *dir, Token: os.Getenv("FINCH_API_TOKEN"), Alerts: inbox, Teach: teacher, Start: func(b string) error { return start(b) },
		Demo: os.Getenv("FINCH_DEMO") == "1", DailyTokens: daily, Actions: signer}
	srv := &http.Server{Addr: *addr, Handler: app.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() {
		<-ctx.Done()
		srv.Close()
	}()
	log.Printf("finch is at http://%s", *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
