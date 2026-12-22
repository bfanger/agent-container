#!/bin/sh
sed -i "s|\"/_PLACEHOLDER_\":|\"$PWD\":|" "$HOME/.claude.json"

if [ -z "$INIT_HERDR" ]; then
  (/home/assistant/.config/update.sh claude claude --update &)
  (/home/assistant/.config/update.sh pi pi update &)
fi

if [ $# -gt 0 ]; then
  exec "$@"
fi

if [ -n "$INIT_HERDR" ]; then
  herdr server >/dev/null 2>&1 &
  tries=0
  until herdr workspace list >/dev/null 2>&1 || [ $tries -ge 100 ]; do
    tries=$((tries + 1))
    sleep 0.05
  done
  pane=$(herdr workspace create --cwd "$PWD" --focus | jq -r .result.root_pane.pane_id)
  [ -n "$pane" ] && herdr pane run "$pane" "$INIT_HERDR" >/dev/null
fi

exec herdr
