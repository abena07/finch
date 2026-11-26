#!/bin/sh
# starts finch on its sprite. ~/.finch/env holds SPRITES_TOKEN,
# ANTHROPIC_CONNECTION_ID and FINCH_API_TOKEN, readable only by this user.
set -eu
cd /home/sprite/finch
set -a
. /home/sprite/.finch/env
set +a
umask 077
exec ./finch serve -addr :8080 -db /home/sprite/finch/finch.db -llm claude -creature finch-creature-1 -scout finch-creature-scout
