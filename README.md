# finch

finch is a personal agent that learns to read your bank and mobile money alerts. like darwin's finches, every parser starts from one ancestor and adapts to its own bank.

**status:** early. the scorer and the evolution loop work, locally with a fake llm and on sprites with claude. there is a plain live page. alerts and the island view are still being built, see the [issues](../../issues).

## how it will work

1. a bank sends you an alert and your phone forwards it to finch
2. if finch knows the bank, that bank's saved parser reads it, with no llm involved
3. if not, finch evolves a new parser: test it, show an llm its mistakes, keep the best children, repeat

each parser is one small python file: alert text in, json out. a parser is scored on practice alerts (train), then checked on alerts the llm never saw (holdout).

## try the scorer

needs go 1.26+ and python 3.

```sh
go run ./cmd/finch score
go run ./cmd/finch score -bank uk-bank -v
go test ./...
```

the local runner is not a sandbox. only use it with parsers you trust.

## try the evolution loop

```sh
go run ./cmd/finch evolve -bank us-card
```

this uses a fake llm that adds prepared code, so it is free and safe to run locally. its scores say nothing about a real llm. after each generation the llm also chooses whether to continue, branch, stop or ask for more examples. stop it at any time and run it again to resume. state is kept in `finch.db`.

## see it live

```sh
export FINCH_API_TOKEN=$(openssl rand -hex 32)
go run ./cmd/finch serve
curl -X POST -H "Authorization: Bearer $FINCH_API_TOKEN" http://127.0.0.1:8080/evolve/us-card
```

open http://127.0.0.1:8080. the page shows scores, the family tree and the notebook, never alert text. code is hidden for banks with private samples. it disconnects after 5 quiet minutes so an open tab cannot keep a sprite awake. unfinished runs resume when the server starts.

## run it on sprites

needs a sprite for finch (`finch-nature`), a creature sprite (`finch-creature-1`), an anthropic connector that only `finch-nature` may use, and a sprites token limited to the `finch-creature` prefix. see `.env.example`. on `finch-nature`:

```sh
./finch evolve -llm claude -creature finch-creature-1 -bank uk-bank
```

parsers written by claude only ever run in a creature. a run stops after 10 minutes (`-limit`), 8 generations or 200k tokens, and can be resumed.

first run, november 24, before parsers read account numbers: on 15 made-up uk alerts, the ancestor scored 41% on the 10 practice alerts and 43% on the 5 held-out ones. after 2 generations of 2 children, the best parser scored 100% on both. it took 78 seconds and 23k tokens, about $0.008. five held-out alerts is a small test.

## sample data

`testdata/` holds made-up alerts modelled on real formats. put your own in `testdata/private/<bank>.json`, which git ignores.

## hackathon

built for fly.io's hacksgiving, november 23 to 29, 2026. it will run on sprites and call claude through a sprites connector.
