# finch

**finch is a personal agent on three fly.io sprites. it uses the sprites anthropic connector to build its own parsers, then runs them without ai.** it reads the sms notifications from your bank and mobile money, and tells your phone about a double charge, a price rise or a charge after you cancelled.

**one ancestor, a parser for every bank.** finch teaches itself to read the money texts my bank and mobile money send me. claude breeds tiny python parsers, a sealed fly.io sprite puts each one to the test, and only the fittest live on. after that, the winner reads every new text from that bank on its own, with no ai: fast, free and private. made for the fly.io hacksgiving.







https://github.com/user-attachments/assets/eb0667a0-b1e3-46dc-bf3d-bbcb80e827cd




*under two minutes: finch's own pixel art and two clips of the real app.*

## the problem

three things text me about money: my ghanaian bank, my mobile money wallet and a second bank. none of them agree on how to write it. one says `GHS 50.00 debited from A/C xx1234`, another `Payment made for GHS 30.00 to...`, the third `credited with GHS1,500.00`. most budget apps can't link to accounts like these, so these texts are all the record i have.

hand-written patterns snap the day a bank rewords a message. handing every text to an llm is slow, costs money each time, and means a model reads my finances forever. finch asks claude for help once per bank, to grow a parser, and then stops asking.

## the idea

finch lives on three sprites. **nature** (`finch-nature`) runs the island view, the inbox, alert reading and evolution, and keeps the results. **the creature** (`finch-creature-1`) is a sealed box with no internet, and it is the only place a parser claude wrote is ever run. **the scout** (`finch-creature-scout`) is the opposite: it has internet but holds nothing secret, and it opens links from texts in a throwaway browser so your phone never has to. claude haiku 5.5 writes the parsers, drafts labels for a new bank's texts and keeps the field notebook. it is reached through the sprites anthropic connector, which holds the key.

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

## why it's an agent

finch acts on its own, and only calls claude where judgement is needed:

- **it runs evolution itself.** after every generation, claude as the naturalist decides whether to continue, branch, stop or ask for more examples, and writes up what it saw.
- **it notices when something changes,** and decides what to do. when a bank rewords its texts, the naturalist judges whether they are payments written a new way, too few to tell, or junk like a promotion or a scam. if it wants to re-learn, finch drafts the answers itself and asks you to check them; nothing is learned until you approve. it also flags a price that rises and a charge that comes twice or after you cancelled.
- **it tells you at once.** a double charge, a price rise or a charge after you cancelled goes to your phone as it happens, with a line from the naturalist.
- **it goes and looks.** when a text holds a link, it sends the scout to browse it in a throwaway sprite and decides whether it's a scam.

what it deliberately doesn't do is send every text to a model. once a bank has a winning parser, reading that bank takes seconds and costs nothing.

## take the tour

the live site is **https://finch-nature-yffy.sprites.app**, a demo copy filled with invented data. a sprite naps when it is idle, so give the first page about 10 seconds to wake it.

1. **the islands.** every island is a bank and every bird a parser. `gh-bank` and `uk-bank` read `100% 100%`: practice texts, then hidden texts. click an island for its party, quest log and the naturalist's field notebook, and a `uk-bank` bird to read the python claude wrote.
2. **the table view**, linked under the title, tells the same story in tables.
3. **the inbox** (`/inbox`). enter the demo token from the hacksgiving submission form. a "try it" box has six buttons, each saying what to expect: a normal bank text, a bank that rewords its texts, a charge after you cancelled, a scam text, a text with a normal link, and six texts from a bank finch has never seen.
4. **already waiting** in the inbox: a price rise, a double charge and a late payment under subscriptions, and a monthly report with a note from the naturalist. claude has a daily limit there, and reading a text never uses it.

## what the evolution found

every run below used claude haiku 5.5, and the uk ones used invented alerts:

| date | parsers read | practice | hidden | time | cost |
|---|---|---|---|---|---|
| november 24 | 7 fields | 41% to 100% (10 alerts) | 43% to 100% (5 alerts) | 78 s | $0.008 |
| november 25 | 8 fields, with the account | 44% to 100% (14 alerts) | 45% to 100% (7 alerts) | 174 s | $0.018 |
| november 25 | 8 fields, rwandan mobile money, with names and ids replaced | 15% to 100% (20 alerts) | 20% to 100% (10 alerts) | 233 s | $0.018 |
| november 25 | 8 fields, a ghanaian bank taught from the inbox, labels drafted by claude and checked by hand | 45% to 100% (8 alerts) | 44% to 100% (4 alerts) | 130 s | $0.008 |

treat these as small experiments. the hidden alerts follow the same layouts as the practice ones.

## inside finch

### one generation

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

a bank begins with one plain ancestor parser that takes an alert's text and returns json. finch marks it against the practice texts one field at a time: is it a transaction, the amount, currency, direction, counterparty, date, balance after and account. getting "is it a transaction" wrong earns 0. claude then breeds 4 children from their parents' mistakes, and the strongest 2 of the whole population carry on. at the end of each generation claude, playing the naturalist, decides to continue, branch, stop or ask for more examples, and adds an entry to the field notebook. a run stops at whichever comes first: 95% on practice texts, 8 generations, 200k tokens or 10 minutes. a stopped run can pick up where it left off.

### the hidden test

one text in every three is set aside. claude never reads it and it plays no part in who survives. it is there to tell a parser that understood a bank's format from one that memorized its practice texts.

### the sealed creature

code claude writes only ever runs inside the creature sprite. there it runs as a user without root, in network, mount, pid, ipc and uts namespaces of its own, with the internet cut off, a throwaway filesystem laid over anything private, and caps of 512 mb of memory, 4 mb files, 64 open files and 32 processes, plus a time limit on each text. a self-check goes first, and the sprite is reset afterwards. a parser that hangs, crashes or floods its output simply dies.

### when a text arrives

texts come in from the phone ([iphone shortcut](docs/ios-shortcut.md)) or get pasted into the inbox. finch works out the bank from the sender, hands the text to that bank's winner inside the creature and double-checks the answer, since that code is untrusted. no llm takes part. a text that shows up twice within 10 minutes is only counted once, and a text without a date gets the day it arrived, marked as assumed.

### a link in a text

scam texts arrive in the same inbox as real ones: "your wallet is on hold, confirm your pin here". when a text holds a link, finch hands it to the scout, which opens it in a fresh headless browser set up like a phone, follows every redirect, notes any box asking for a pin, password, one-time code or card number, catches any download, and takes a screenshot. the scout is then put back to a clean checkpoint, so nothing a page leaves behind survives.

fixed rules make the call:

- **scam**: the page asks for a pin, password, code or card number, since banks and mobile money never ask for these through a link in a text, or it tries to put an app on your phone.
- **be careful**: it hides behind a link shortener, sends you on to a different site, uses a bare number address or look-alike letters, or couldn't be opened.
- **looks fine**: none of the above.

claude then puts the verdict into one plain sentence. it is told the page's words are untrusted and it cannot change the verdict. a link checked in the last day is not opened again.

### a bank finch has never met

paste 6 or more texts from it. claude suggests the answers, you correct whatever is wrong, and finch evolves a parser from them. nothing goes to claude until you press the button.

### what it keeps an eye on

all of this comes from the texts alone, with no llm:

- **balances**: the most recent balance each account reported, flagged if it doesn't match the payments since.
- **subscriptions**: 3 or more charges roughly a month apart, with when the next one is due.
- **a price rise** of 3% or more, noting when the exchange rate might explain it.
- **a late payment**, more than 7 days after it was due.
- **a double charge**, two within 10 days.
- **a charge after cancelling**, once you have marked a subscription cancelled.
- **a phone notification** for a double charge, a price rise or a charge after you cancelled, sent as it happens, once, for charges from the last two weeks. it carries the name, the amount, the date and one line from the naturalist, written from those sums alone and within the daily claude limit; it never carries the text. finch posts to an ntfy topic, or to a discord or slack webhook. on ntfy it comes with buttons: "that's fine", "i cancelled this", which marks the subscription cancelled, and "open inbox". each button is signed by finch, works once and expires after a week; on discord or slack they are links to a confirm page, so a link preview can't press them. when the naturalist wants to re-learn a bank, a notification says so in fixed words, never its reason, with a "check answers" button. on the live demo, the inbox lists what was sent and which button was pressed.
- **a monthly report**: money in and out across every account, the change since last month, the five places most money went, the biggest payment and what subscriptions cost a month. finch does the sums; on request claude, as the naturalist, writes a short note about the month from those sums alone, never the texts, and the note is kept so it is only written once.
- **a bank that rewords its texts**: 2 in a row the parser couldn't read, or set aside even though they show an amount in that bank's currency. the naturalist then decides on its own, at most once a day per bank: re-learn, wait for more texts, or ignore them as not payments. it is told the texts are untrusted, since anyone can send them. to re-learn, finch drafts answers for you to check, then evolves from those texts plus the old ones, and the current parser keeps working until a new one passes. the re-learn button stays as a manual override, and when the daily claude limit is reached the button is the only way.

## keeping your money private

- **parsers and your data never share a machine.** they run in the creature, described above.
- **hidden texts stay away from claude,** and they never choose who survives.
- **the naturalist's monthly note sees totals and place names,** never the texts themselves.
- **links open on the scout, never next to your data.** it has internet but no secrets, and it is wiped back to a clean checkpoint after every page.
- **finch never holds the api key.** the sprites connector keeps it, and only finch's sprite is allowed to use it.
- **original texts are removed after 30 days.** what finch read from them stays.
- **public pages never show the text of an alert,** and a bank's code is kept out of sight when its texts are private. anything that reads or changes your data needs the token.

## a pocket field guide

- **nature**: the sprite that runs finch and holds the results.
- **creature**: the sealed sprite where parsers run.
- **scout**: the sprite with internet and no secrets that opens links from texts.
- **ancestor**: the plain parser every bank begins with.
- **finch** or **bird**: one parser.
- **island**: one bank.
- **practice texts**: the texts claude sees and finches are marked on.
- **hidden texts**: the texts claude never sees, used to test the winner.
- **generation**: one round, where claude writes children, everyone is scored and the top 2 survive.
- **party**: the finches still alive on an island.
- **quest log**: each step of the proof for the latest run.
- **field notebook**: the naturalist's entries, one for each generation.

## build it

you need go 1.26 or newer and python 3. with no sprites, the whole thing runs on your own machine against a stand-in llm that hands back prepared code, so it is free. its scores tell you nothing about claude, and on the sample banks it falls short of the target, so it won't give you a parser for real texts.

```sh
go test ./...
go run ./cmd/finch score -bank uk-bank -v       # score the ancestor
go run ./cmd/finch evolve -bank us-card          # watch a fake evolution
export FINCH_API_TOKEN=$(openssl rand -hex 32)
go run ./cmd/finch serve                         # open http://127.0.0.1:8080
```

running parsers locally is not sandboxed, so stick to parsers you trust.

for sprites, set up a sprite for finch (`finch-nature`), a creature sprite (`finch-creature-1`), a scout sprite (`finch-creature-scout`) with playwright and chromium installed, an anthropic connector only `finch-nature` can use, and a sprites token restricted to the `finch-creature` prefix. `.env.example` lists the settings. to get phone notifications, set `FINCH_NOTIFY` to an ntfy topic such as `https://ntfy.sh/a-long-secret-name` and subscribe to it in the ntfy app, or set it to a discord or slack webhook. set `FINCH_URL` to finch's public address so notifications carry buttons. put them in `~/.finch/env` on `finch-nature` and start finch as a service that sleeps when nobody needs it:

```sh
sprite-env services create finch --cmd /home/sprite/finch/run.sh --http-port 8080
```

the alerts in `testdata/` are invented, modelled on real formats. your own belong in `testdata/private/<bank>.json`, which git leaves out.

## what finch can't do yet

- there are only a few hidden texts and they share layouts with the practice ones, so 100% means finch mastered those layouts, not every message a bank might send.
- the link check catches pages that ask for secrets or push downloads. a scam page that only shows a phone number to call, or that hides from browsers it doesn't like, can still look fine.
- it only reads text alerts, mostly in english.
- on the live demo every visitor shares one token, so you may spot texts someone else pasted.
