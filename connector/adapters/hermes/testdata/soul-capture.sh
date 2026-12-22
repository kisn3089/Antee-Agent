#!/bin/bash
# usage: cap.sh name...   (requests in /tmp/soulcap/req/<name>.request.json, output /tmp/soulcap/out/)
set -u
export HISTFILE=/dev/null
umask 077
B=http://127.0.0.1:8642
O=/tmp/soulcap/out; mkdir -p "$O"
KEY=$(sed -n 's/^API_SERVER_KEY=//p' "$HOME/.hermes/.env" | tail -1 | tr -d '"'"'"'\r')
auth() { printf 'Authorization: Bearer %s\n' "$KEY"; }
c() { curl -sS -H @<(auth) "$@"; }
for n in "$@"; do
  R=/tmp/soulcap/req/$n.request.json
  sid=$(/usr/bin/python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["session_id"])' "$R")
  c -X POST -H 'Content-Type: application/json' --data-binary @"$R" "$B/v1/runs" -o "$O/$n.create.json"
  rid=$(/usr/bin/python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["run_id"])' "$O/$n.create.json") || continue
  c -N --max-time 240 "$B/v1/runs/$rid/events" -o "$O/$n.events.sse" 2>"$O/$n.events.err" &
  ep=$!
  for i in $(seq 1 120); do
    sleep 2
    c "$B/v1/runs/$rid" -o "$O/$n.poll.json"
    st=$(/usr/bin/python3 -c 'import json,sys;d=json.load(open(sys.argv[1]));print(d["status"], len(d.get("pending_controls") or []))' "$O/$n.poll.json")
    case "$st" in
      completed*|failed*|cancelled*) break;;
      *" 0") ;;
      *) cp "$O/$n.poll.json" "$O/$n.status-waiting.json"; c -X POST "$B/v1/runs/$rid/stop" -o "$O/$n.stop-response.json";;
    esac
  done
  wait $ep
  c "$B/v1/runs/$rid" -o "$O/$n.status.json"
  rm -f "$O/$n.poll.json"
  c -w '%{http_code}' "$B/api/sessions/$sid" -o "$O/$n.session.json" > "$O/$n.session.status-code.txt"
  c -w '%{http_code}' -X DELETE "$B/api/sessions/$sid" -o "$O/$n.delete.json" > "$O/$n.delete.status-code.txt"
done
