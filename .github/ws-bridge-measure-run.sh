#!/usr/bin/env bash
# Runs one WS bridge load combination REPEATS times. Each repeat starts a fresh
# gateway process and a fresh driver process in separate memory cages.
# Env: BIN OUT USERS SIZE QUOTA CANDIDATE REPEATS MODE SWAP SOAK_SECONDS HINT
#      VARIANT REP_START REP_END
set -u
case "$QUOTA" in
  prod) total=4096; ws=2048 ;;
  future) total=8192; ws=6144 ;;
  *) echo "unknown quota $QUOTA"; exit 2 ;;
esac
swap="${SWAP:-0}"
failed=0
for repeat in $(seq "${REP_START:-1}" "${REP_END:-${REPEATS:-1}}"); do
  name="size${SIZE}-${QUOTA}-${CANDIDATE}-${MODE}${VARIANT:+_$VARIANT}-swap${swap}-hint${HINT:-0}-rep${repeat}"
  dir="$OUT/$name"
  mkdir -p "$dir"
  unit="wsload-gw-${repeat}-$$"
  common=(
    --setenv=SUB2API_WS_LOAD_MODE="$MODE"
    --setenv=SUB2API_WS_LOAD_VARIANT="${VARIANT:-}"
    --setenv=SUB2API_WS_LOAD_CANDIDATE="$CANDIDATE"
    --setenv=SUB2API_WS_LOAD_QUOTA="$QUOTA"
    --setenv=SUB2API_WS_LOAD_SWAP="$swap"
    --setenv=SUB2API_WS_LOAD_USERS="$USERS"
    --setenv=SUB2API_WS_LOAD_SIZE_MIB="$SIZE"
    --setenv=SUB2API_WS_LOAD_REPEAT="$repeat"
    --setenv=SUB2API_WS_LOAD_SOAK_SECONDS="${SOAK_SECONDS:-600}"
    --setenv=SUB2API_WS_LOAD_TOTAL_MIB="$total"
    --setenv=SUB2API_WS_LOAD_WS_MIB="$ws"
    --setenv=SUB2API_WS_LOAD_CONN_MIB=768
    --setenv=SUB2API_WS_LOAD_USER_MIB=1024
    --setenv=SUB2API_WS_LOAD_OUT="$dir/result.jsonl"
    --setenv=SUB2API_WS_LOAD_STATE_FILE="$dir/gateway-state.json"
  )
  gateway_env=(--setenv=SUB2API_WS_LOAD_ROLE=gateway --setenv=GOMEMLIMIT=12GiB)
  if [ "$CANDIDATE" != base ]; then
    gateway_env+=(--setenv=SUB2API_WS_BRIDGE_COPY_MODE="$CANDIDATE")
  fi
  if [ "${HINT:-0}" = 1 ]; then
    gateway_env+=(--setenv=SUB2API_WS_TOTAL_QUOTA_HINT=1)
  fi
  if [ "$MODE" = s7 ]; then
    gateway_env+=(--setenv=GODEBUG=gctrace=1)
  fi
  echo "=== $name"
  free -m
  # OOMPolicy=continue keeps the small wrapper shell alive so the exit code and
  # memory.events are still written when the test binary is OOM killed.
  sudo systemd-run --unit="$unit" --wait --pipe --collect \
    --uid="$(id -u)" --gid="$(id -g)" --working-directory="$dir" \
    -p MemoryMax=13G -p MemorySwapMax="$swap" -p CPUQuota=300% -p OOMPolicy=continue -p RuntimeMaxSec=2900s \
    "${common[@]}" "${gateway_env[@]}" \
    /usr/bin/env bash -c '"$1" -test.v -test.run="^TestWSBridgeLoad\$" -test.timeout=48m
      echo $? > gateway.exit
      cg="/sys/fs/cgroup$(sed -n "s/^0:://p" /proc/self/cgroup)"
      cat "$cg/memory.events" > memory.events
      cat "$cg/memory.peak" > memory.peak
      cat "$cg/memory.swap.peak" > memory.swap.peak' _ "$BIN" > "$dir/gateway.log" 2>&1 &
  gateway_pid=$!
  sudo systemd-run --unit="wsload-driver-${repeat}-$$" --wait --pipe --collect \
    --uid="$(id -u)" --gid="$(id -g)" --working-directory="$dir" \
    -p MemoryMax=1500M -p MemorySwapMax=0 -p CPUQuota=100% -p RuntimeMaxSec=2800s \
    "${common[@]}" --setenv=SUB2API_WS_LOAD_ROLE=driver --setenv=GOMEMLIMIT=1200MiB \
    "$BIN" -test.v -test.run='^TestWSBridgeLoad$' -test.timeout=45m > "$dir/driver.log" 2>&1
  driver_exit=$?
  echo "$driver_exit" > "$dir/driver.exit"
  if [ "$driver_exit" != 0 ]; then
    sleep 20
    sudo systemctl stop "$unit" 2>/dev/null || true
  fi
  wait "$gateway_pid"
  sudo dmesg | grep -iE 'oom|out of memory|killed process' > "$dir/dmesg-oom.txt" || true
  gateway_exit="$(cat "$dir/gateway.exit" 2>/dev/null || echo missing)"
  echo "driver exit=$driver_exit gateway exit=$gateway_exit"
  echo "memory.events:"; cat "$dir/memory.events" 2>/dev/null
  echo "memory.peak: $(cat "$dir/memory.peak" 2>/dev/null)"
  bad=0
  [ "$driver_exit" = 0 ] || bad=1
  [ "$gateway_exit" = 0 ] || bad=1
  grep -qE '^panic:|http: panic serving|^fatal error:|^panic: gateway handler' "$dir/gateway.log" && bad=1
  grep -qE '^oom_kill [1-9]' "$dir/memory.events" 2>/dev/null && bad=1
  grep -E 'WSLOAD_FAILURE|"type":"summary"|--- FAIL|^panic|^fatal error' "$dir/driver.log" | cut -c1-2000
  if [ "$bad" != 0 ]; then
    failed=1
    echo "--- gateway.log tail"; tail -n 60 "$dir/gateway.log" | cut -c1-1000
    echo "--- driver.log tail"; tail -n 60 "$dir/driver.log" | cut -c1-1000
  fi
  # Application logs can be large; keep head and tail.
  for log in "$dir/gateway.log" "$dir/driver.log"; do
    if [ "$(stat -c %s "$log")" -gt 8000000 ]; then
      { head -c 4000000 "$log"; echo; echo '--- cut ---'; tail -c 4000000 "$log"; } > "$log.cut"
      mv "$log.cut" "$log"
    fi
  done
done
exit "$failed"
