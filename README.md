# finch

finch is a personal agent that learns to read your bank and mobile money alerts. like darwin's finches, every parser starts from one ancestor and adapts to its own bank.

**status:** early. the scorer and the evolution loop work locally with a fake llm. the real llm, sprites and the live page are still being built, see the [issues](../../issues).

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

## sample data

`testdata/` holds made-up alerts modelled on real formats. put your own in `testdata/private/<bank>.json`, which git ignores.

## hackathon

built for fly.io's hacksgiving, november 23 to 29, 2026. it will run on sprites and call claude through a sprites connector.
