#!/bin/sh
# Run update in the background and delay starting until update completes
# usage: update.sh <bin> <updater command...>
bin=$1
shift

REAL=/home/assistant/.local/bin/$bin
SHIM=/home/assistant/.local/share/vite-plus/bin/$bin
LOG=/tmp/update_$bin.log

"$@" >"$LOG" 2>&1 &
pid=$!

mkdir -p "${SHIM%/*}"
cat >"$SHIM" <<EOF
#!/bin/sh
tail -n +1 -f --pid=$pid $LOG
exec $REAL "\$@"
EOF
chmod +x "$SHIM"

wait $pid
status=$?
rm -f "$SHIM"
[ $status -eq 0 ] && rm -f "$LOG"
exit $status
