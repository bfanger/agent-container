#!/bin/sh
sed -i "s|\"/_PLACEHOLDER_\":|\"$PWD\":|" "$HOME/.claude.json"

/home/assistant/.config/update.sh

exec /home/assistant/.local/bin/herdr "$@"
