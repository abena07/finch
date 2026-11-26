# finch

finch is a personal agent that learns to read the texts your bank and mobile money send you. claude writes small python parsers, sealed fly.io sprites test them, and only the fittest survive. the winner then reads that bank's texts with no ai at all: fast, free and private.

like darwin's finches, every parser starts from one ancestor and adapts to its own bank.

## why

every bank writes its alerts differently: `GHS 50.00 debited from A/C xx1234`, `Confirmed. Ksh500 sent to...`, `You spent £12.40 at...`. regex breaks when a bank changes a word, and sending every text to an llm is slow, costs money and shares your money life with a model forever. finch uses claude once, to grow a parser, then never again for that bank.

## what it does

- **evolves a parser per bank.** claude writes children from their parents' mistakes. each runs in a fresh sealed sprite with no internet. the best two live, the rest die.
- **proves it.** every bank keeps hidden texts that claude never sees. a parser that only memorized fails them.
- **reads your texts.** forward texts from your phone or paste them in. finch reads the amount, direction, counterparty, date, balance and account, and keeps each account's latest balance.
- **learns a new bank.** paste 6 texts from a bank finch has never seen. claude drafts the answers, you tick them, and finch evolves a parser for it.
- **notices when a bank changes how it writes.** if the parser stops reading a bank's texts, or skips ones that look like payments, finch flags it. one click re-teaches it from those texts, keeping the old ones, and the old parser stays in use until a new one passes.
- **watches subscriptions.** it finds payments that repeat about monthly and warns when the price goes up, one is late, one is charged twice, or one is charged after you cancelled.
- **shows its work.** an island view: each bank is an island, each parser a bird. a quest log shows each step of the proof, and a naturalist writes up every generation.

## how it works

```mermaid
flowchart LR
  phone["your phone"] -->|bank text| nature

  subgraph sprites["fly.io sprites"]
    nature["nature<br/>runs finch, keeps the results"]
    creature["creature<br/>sealed box, no internet"]
    nature -->|parser and texts| creature
    creature -->|what it read| nature
  end

  nature -->|"parser and its mistakes"| gateway["sprites connector<br/>holds the key"]
  gateway --> claude["claude"]
  claude -->|new parsers| gateway
  gateway --> nature
  nature --> page["live page"]
```

each bank's parser evolves like this:

```mermaid
flowchart TD
  ancestor["one simple ancestor"] --> score["score on practice texts"]
  score --> good{"95% or better?"}
  good -->|no| keep["keep the best two"]
  keep --> choose["claude chooses: continue, branch, stop or ask"]
  choose --> children["claude writes new children from the mistakes"]
  children --> score
  good -->|yes| hidden["check the score on hidden texts"]
  hidden --> save["save the winner"]
  save --> daily["it reads that bank's texts, with no llm"]
```

each parser is one small python file: alert text in, json out. hidden texts never reach claude and never decide who survives, so they show whether a parser learned the format or just memorized. runs also stop at a limit on generations, tokens and time.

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

open http://127.0.0.1:8080. each bank is an island and each parser a bird, coloured by accuracy: new ones hatch, weak ones die, and a proof panel shows each step of testing. `/table` has the same data as tables. pages never show alert text. code is hidden for banks with private samples. it disconnects after 5 quiet minutes so an open tab cannot keep a sprite awake. unfinished runs resume when the server starts.

## read alerts

send a text to `POST /alerts`, and link each sender to a bank with `PUT /senders`. the bank's parser reads it, with no llm. if there is no parser yet, the alert waits. once 6 texts from a new bank are waiting, `/inbox` can ask claude to draft their answers. you check them, then finch evolves a parser. drafting sends those texts to claude, and nothing is sent until you press the button. `GET /alerts` shows what was read and `GET /accounts` shows the latest balance the bank stated for each account, and `GET /subscriptions` lists payments that repeat about monthly: when the next is due, when the price changes, when one is late, and when one is charged after you marked it cancelled. all of these need the token. or open `/inbox` and paste a text. see [forwarding texts from an iphone](docs/ios-shortcut.md).

## run it on sprites

needs a sprite for finch (`finch-nature`), a creature sprite (`finch-creature-1`), an anthropic connector that only `finch-nature` may use, and a sprites token limited to the `finch-creature` prefix. see `.env.example`. on `finch-nature`:

```sh
./finch evolve -llm claude -creature finch-creature-1 -bank uk-bank
```

to run it as a service that sleeps when idle, put the environment in `~/.finch/env` and use `deploy/run.sh`:

```sh
sprite-env services create finch --cmd /home/sprite/finch/run.sh --http-port 8080
```

parsers written by claude only ever run in a creature. a run stops after 10 minutes (`-limit`), 8 generations or 200k tokens, and can be resumed.

real runs with claude haiku 5.5. the uk runs used made-up alerts:

| date | parsers read | practice | hidden | time | cost |
|---|---|---|---|---|---|
| november 24 | 7 fields | 41% to 100% (10 alerts) | 43% to 100% (5 alerts) | 78 s | $0.008 |
| november 25 | 8 fields, with the account | 44% to 100% (14 alerts) | 45% to 100% (7 alerts) | 174 s | $0.018 |
| november 25 | 8 fields, rwandan mobile money, with names and ids replaced | 15% to 100% (20 alerts) | 20% to 100% (10 alerts) | 233 s | $0.018 |
| november 25 | 8 fields, a ghanaian bank taught from the inbox, labels drafted by claude and checked by hand | 45% to 100% (8 alerts) | 44% to 100% (4 alerts) | 130 s | $0.008 |

these are small tests, and the hidden alerts use the same layouts as the practice ones.

## sample data

`testdata/` holds made-up alerts modelled on real formats. put your own in `testdata/private/<bank>.json`, which git ignores.

## safety

- **parsers never run next to your data.** each one runs in a creature sprite: no network, its own mount, pid, ipc and uts namespaces, a throwaway filesystem, a non-root user, limits on time, memory, processes and output, and a reset after every use.
- **claude never sees the hidden texts,** and they never decide who survives.
- **the api key never touches finch.** claude is reached through a sprites connector that holds the key and only finch's sprite may use.
- **texts are deleted after 30 days.** pages never show alert text, and every endpoint that reads or writes your data needs a token.

## hackathon

built for fly.io's hacksgiving, november 23 to 29, 2026. it runs on sprites and calls claude through a sprites connector.
