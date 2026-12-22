#!/bin/sh
sed -i "s|\"/_PLACEHOLDER_\":|\"$PWD\":|" "$HOME/.claude.json"

(/home/assistant/.config/update.sh claude claude --update &)
(/home/assistant/.config/update.sh pi pi update &)

if [ $# -gt 0 ]; then
  exec "$@"
fi

HERDR=/home/assistant/.local/bin/herdr

if [ -n "$INIT_HERDR" ]; then
  $HERDR server >/dev/null 2>&1 &
  tries=0
  until $HERDR workspace list >/dev/null 2>&1 || [ $tries -ge 50 ]; do
    tries=$((tries + 1))
    sleep 0.1
  done
  pane=$($HERDR workspace create --cwd "$PWD" --focus | jq -r .result.root_pane.pane_id)
  [ -n "$pane" ] && $HERDR pane run "$pane" "$INIT_HERDR" >/dev/null
fi

exec $HERDR
