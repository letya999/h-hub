#!/bin/bash
C=smoke14b
docker rm -f $C >/dev/null 2>&1 || true
docker volume rm smoke-ws >/dev/null 2>&1; docker volume create smoke-ws >/dev/null
docker run -d --name $C --network none --cap-drop ALL --read-only \
  --security-opt no-new-privileges -u 65534:65534 \
  --tmpfs /tmp:rw,exec,nosuid,uid=65534,gid=65534,mode=0700,size=256m \
  --tmpfs /cache:rw,exec,nosuid,uid=65534,gid=65534,mode=0700,size=256m \
  --tmpfs /run/hhub:rw,noexec,nosuid,uid=65534,gid=65534,mode=0700,size=1m \
  --tmpfs /run/hhub-worker:rw,nosuid,uid=65534,gid=65534,mode=0700,size=1m \
  -v smoke-ws:/workspace \
  hhub-terminal-worker:14b >/dev/null
sleep 1
TOKEN=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
echo -n "$TOKEN" | docker exec -i $C /cellinit install-token
echo '{"ro":[],"rw":["/workspace"]}' | docker exec -i $C /cellinit install-hardening
sleep 0.5

post() {
docker exec -i $C python3 - "$TOKEN" "$1" "$2" <<'PYEOF'
import sys, json, urllib.request
token, path, body = sys.argv[1], sys.argv[2], sys.argv[3]
req = urllib.request.Request("http://127.0.0.1:9000"+path, data=body.encode(),
  headers={"Authorization": "Bearer "+token, "Content-Type": "application/json", "Idempotency-Key": "smoke-"+str(abs(hash(body))%999999)})
try:
    print(urllib.request.urlopen(req, timeout=60).read().decode())
except urllib.error.HTTPError as e:
    print("HTTP", e.code, e.read().decode()[:300])
except Exception as e:
    print("ERR", e)
PYEOF
}

echo "=== 1. bash command pipeline ==="
post /exec '{"command":"echo hello | rev","timeout_ms":5000}'
echo "=== 2. landlock: write /etc denied, /var denied, token unreadable, workspace allowed ==="
post /exec '{"command":"echo x > /etc/evil 2>&1; echo rc-etc=$?; echo x > /var/evil 2>&1; echo rc-var=$?; cat /run/hhub/generation 2>&1; echo rc-token=$?; echo ok > /workspace/w.txt && echo rc-ws=$?","timeout_ms":5000}'
echo "=== 3. seccomp: unshare EPERM(1) ==="
post /exec '{"command":"python3 -c \"import ctypes;l=ctypes.CDLL(None,use_errno=True);r=l.unshare(0x10000000);print(str(r)+chr(45)+str(ctypes.get_errno()))\"","timeout_ms":5000}'
echo "=== 4. no network ==="
post /exec '{"command":"python3 -c \"import socket;s=socket.socket();s.settimeout(2);s.connect((chr(49)+chr(46)+chr(49)+chr(46)+chr(49)+chr(46)+chr(49),443))\" 2>&1 | tail -c 60","timeout_ms":8000}'
echo "=== 5. PTY session ==="
R=$(post /exec '{"command":"bash","pty":true,"timeout_ms":0,"yield_ms":1500}')
echo "$R"
SID=$(echo "$R" | sed -n 's/.*"session":"\([^"]*\)".*/\1/p')
echo "session=$SID"
post /write "{\"session\":\"$SID\",\"data\":\"export X=42; cd /tmp; echo MARK-\\$X\\n\",\"yield_ms\":1000}"
post /write "{\"session\":\"$SID\",\"data\":\"sleep 600\\n\",\"yield_ms\":500}"
post /write "{\"session\":\"$SID\",\"key\":\"ctrl-c\",\"yield_ms\":1000}"
post /write "{\"session\":\"$SID\",\"data\":\"echo alive-in-\\$(pwd)\\n\",\"yield_ms\":1000}"
echo "=== 6. go compile ==="
post /exec '{"command":"printf \"package main\\nimport \\\"fmt\\\"\\nfunc main(){fmt.Println(\\\"gobin-ok\\\")}\\n\" > /tmp/h.go && go run /tmp/h.go 2>&1 | tail -2","timeout_ms":120000,"yield_ms":55000}'
echo "=== 7. list ==="
post /list '{}'
docker rm -f $C >/dev/null 2>&1
echo "=== SMOKE DONE ==="
