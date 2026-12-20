#!/bin/sh
sed -i "s|\"/_PLACEHOLDER_\":|\"$PWD\":|" "$HOME/.claude.json"

(/home/assistant/.config/update.sh claude claude --update &)
(/home/assistant/.config/update.sh pi pi update &)

if [ $# -gt 0 ]; then
  exec "$@"
else
  exec /home/assistant/.local/bin/herdr
fi

