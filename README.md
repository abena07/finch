# finch

finch is a personal agent that learns to read the texts your bank and mobile money send you. i built it on fly.io sprites for the fly.io hacksgiving. it runs on two sprites and reaches claude through the sprites anthropic connector.

claude writes small python parsers. each one is tested in a sealed sprite with no internet, the weak ones die and the best survive, like darwin's finches. the winner then reads that bank's texts with no ai at all: instant, free and private. one ancestor, a parser for every bank.

<!-- demo video: drag finch-demo.mp4 here when editing this file on github.com -->


https://github.com/user-attachments/assets/2307d3f4-dfc6-42d4-a93c-4a02ecfba882


the video is made from the real page's pixel art, plus two clips of the real app. its texts are made up. the music and sound were made for it.

| piece | where it lives |
|---|---|
| finch: the island view, inbox, alert reading and evolution | fly.io sprite `finch-nature` |
| the sealed creature, where every parser claude writes is run | fly.io sprite `finch-creature-1`, no internet |
| writing parsers, labelling a new bank's texts, the field notebook | claude haiku 5.5, through the sprites anthropic connector |

## why

in ghana, my bank, my mobile money and my other bank all text me, and each writes money differently: `GHS 50.00 debited from A/C xx1234`, `Payment made for GHS 30.00 to...`, `credited with GHS1,500.00`. budget apps can't connect to most of these accounts, so the texts are the only record i get. regex breaks when a bank changes a word, and sending every text to an llm is slow, costs money and shares your money life with a model forever. finch uses claude once, to grow a parser, then never again for that bank.

## try it live

open **https://finch-nature-yffy.sprites.app**. it is a demo copy with made-up data. sprites sleep when nobody uses them, so the first request can take around 10 seconds.

1. **the island view.** each island is a bank and each bird a parser. you should see 7 islands. `gh-bank` and `uk-bank` have crowned green birds and say `100% 100%`: practice texts, then hidden texts. the others show an egg and "not evolved yet".
2. **click `gh-bank`.** this is a ghanaian bank taught from real texts with names and numbers changed. the party shows the two surviving finches, the quest log shows each step of the proof, and the field notebook is the naturalist's write-up of the run. its code is hidden, because its texts are private.
3. **click `uk-bank`, then a bird.** this bank uses made-up texts, so you can read the python claude wrote and the diff from its parent.
4. **open the table view** (the link under the title) for the same data as tables.
5. **open the inbox** (`/inbox`) and enter the demo token from the hacksgiving submission form. the live site is a demo copy with made-up texts, so paste anything. a "try it" box at the top has four buttons:
   - **a normal bank text** fills the box. press "read it": finch reads it in a few seconds with no ai, and the balance under accounts follows on from the last one.
   - **the bank changes its wording** sends 2 texts in a new style. a "bank changed?" warning appears with a re-learn button.
   - **a charge after you cancelled** marks a subscription cancelled, then it charges again. a warning appears under subscriptions.
   - **6 texts from a bank finch has never seen** puts them under "teach a new bank". tick them, name the bank and send them to claude. check its answers, then save and evolve: a new island appears on the island view and evolves over a few minutes.

   subscriptions already shows a price that went up, a charge that came twice and one that is late, across two accounts. claude use is capped each day, and reading texts never uses it.

## results

real runs with claude haiku 5.5. the uk runs used made-up alerts:

| date | parsers read | practice | hidden | time | cost |
|---|---|---|---|---|---|
| november 24 | 7 fields | 41% to 100% (10 alerts) | 43% to 100% (5 alerts) | 78 s | $0.008 |
| november 25 | 8 fields, with the account | 44% to 100% (14 alerts) | 45% to 100% (7 alerts) | 174 s | $0.018 |
| november 25 | 8 fields, rwandan mobile money, with names and ids replaced | 15% to 100% (20 alerts) | 20% to 100% (10 alerts) | 233 s | $0.018 |
| november 25 | 8 fields, a ghanaian bank taught from the inbox, labels drafted by claude and checked by hand | 45% to 100% (8 alerts) | 44% to 100% (4 alerts) | 130 s | $0.008 |

these are small tests, and the hidden alerts use the same layouts as the practice ones.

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

**evolution.** a bank starts with one simple ancestor parser: alert text in, json out. finch scores it on the practice texts, field by field: whether it is a transaction, the amount, currency, direction, counterparty, date, balance after and account. a wrong guess about whether it is a transaction scores 0. claude then writes 4 children from the parents' mistakes. the best 2 of everyone survive. after each generation claude, as the naturalist, chooses to continue, branch, stop or ask for more examples, and writes a note for the field notebook. a run ends at 95% on practice texts, 8 generations, 200k tokens or 10 minutes, whichever comes first, and can be resumed.

**hidden texts.** every third text of a bank is hidden. claude never sees it and it never decides who survives. it shows whether a parser learned the format or just memorized the practice texts.

**the sealed creature.** every parser claude writes runs only in the creature sprite, as a non-root user, in its own network, mount, pid, ipc and uts namespaces, with no internet, a throwaway filesystem over everything private, limits of 512 mb memory, 4 mb files, 64 open files and 32 processes, and a time limit per text. a self-check runs first, and the sprite is reset after use. a parser that times out, crashes or prints too much just dies.

**reading alerts.** forward texts from your phone ([iphone shortcut](docs/ios-shortcut.md)) or paste them in the inbox. finch links each sender to a bank, runs that bank's winning parser in the creature and checks what it claims, because its code is untrusted. no llm is involved. the same text arriving twice within 10 minutes counts once. if a text has no date, finch uses the day it arrived and says so.

**teaching a new bank.** paste at least 6 texts from a bank finch has never seen. claude drafts the answers, you check and fix them, and finch evolves a parser for it. nothing is sent to claude until you press the button.

**what finch watches for you.** all from the texts, with no llm:

| watch | when |
|---|---|
| balances | the latest balance each account stated, with a warning when it doesn't add up with the payments in between |
| subscriptions | 3 or more charges about a month apart, with the next due date |
| price going up | 3% or more, with a note when the change could be the exchange rate |
| late | more than 7 days past the due date |
| charged twice | two charges within 10 days |
| charged after you cancelled | you mark it cancelled, then it charges again |
| bank changed its wording | 2 texts in a row that the parser couldn't read, or skipped though they show an amount in that bank's currency. one click re-teaches it from those texts, keeping the old ones, and the old parser stays in use until a new one passes |

## safety

- **parsers never run next to your data.** see the sealed creature above.
- **claude never sees the hidden texts,** and they never decide who survives.
- **the api key never touches finch.** the sprites connector holds it, and only finch's sprite may use it.
- **texts are deleted after 30 days.** what was read from them is kept.
- **public pages never show alert text,** and a bank's code is hidden when its texts are private. every endpoint that reads or writes your data needs the token.

## terms

| word | meaning in finch |
|---|---|
| nature | the sprite that runs finch and keeps the results |
| creature | the sealed sprite where parsers are run |
| ancestor | the simple parser every bank starts from |
| finch, bird | one parser |
| island | one bank |
| practice texts | texts claude sees and finches are scored on |
| hidden texts | texts claude never sees, used to check the winner |
| generation | one round: claude writes children, all are scored, the best 2 survive |
| party | the finches alive on an island |
| quest log | the steps of the proof for the latest run |
| field notebook | the naturalist's notes, one per generation |

## run it yourself

needs go 1.26+ and python 3. without sprites, everything runs on your computer with a fake llm that adds prepared code, so it costs nothing. its scores say nothing about claude, and on the sample banks it stops short of the target, so it will not produce a parser that reads your texts.

```sh
go test ./...
go run ./cmd/finch score -bank uk-bank -v       # score the ancestor
go run ./cmd/finch evolve -bank us-card          # watch a fake evolution
export FINCH_API_TOKEN=$(openssl rand -hex 32)
go run ./cmd/finch serve                         # open http://127.0.0.1:8080
```

the local runner is not a sandbox. only use it with parsers you trust.

on sprites you need a sprite for finch (`finch-nature`), a creature sprite (`finch-creature-1`), an anthropic connector that only `finch-nature` may use, and a sprites token limited to the `finch-creature` prefix. see `.env.example`. put the environment in `~/.finch/env` on `finch-nature`, then run it as a service that sleeps when idle:

```sh
sprite-env services create finch --cmd /home/sprite/finch/run.sh --http-port 8080
```

`testdata/` holds made-up alerts modelled on real formats. put your own in `testdata/private/<bank>.json`, which git ignores.

## limits

- one creature sprite, so parsers are tested one at a time. a generation takes one to two minutes.
- the hidden texts are few and share layouts with the practice ones, so 100% means it learned those layouts, not every text a bank could send.
- finch reads text alerts only, mostly in english.
- the bank-changed check can be set off by promotions that quote an amount. it only suggests re-learning, it never changes a parser by itself.
- subscriptions need 3 charges before they show up.
- the inbox has one owner and one token. the live demo shares one token between visitors, so you may see texts others pasted.
