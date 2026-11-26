#!/bin/sh
# starts the demo copy of finch on its own sprite, with made-up data and its own
# creature. ~/.finch/env holds its own FINCH_API_TOKEN, plus SPRITES_TOKEN and
# ANTHROPIC_CONNECTION_ID. FINCH_DEMO=1 shows the try-it box; FINCH_DAILY_TOKENS
# caps claude use a day.
set -eu
cd /home/sprite/finch
set -a
. /home/sprite/.finch/env
set +a
umask 077
exec ./finch serve -addr :8080 -db /home/sprite/finch/finch.db -llm claude -creature finch-creature-2
