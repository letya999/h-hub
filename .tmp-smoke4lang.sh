#!/bin/bash
# Comprehensive 4-language live smoke: write, build, install to bin/, run, pipeline.
C=smoke4lang
docker rm -f $C >/dev/null 2>&1 || true
docker volume rm smoke4-ws >/dev/null 2>&1; docker volume create smoke4-ws >/dev/null
docker run -d --name $C --network none --cap-drop ALL --read-only \
  --security-opt no-new-privileges -u 65534:65534 \
  --tmpfs /tmp:rw,exec,nosuid,uid=65534,gid=65534,mode=0700,size=256m \
  --tmpfs /cache:rw,exec,nosuid,uid=65534,gid=65534,mode=0700,size=512m \
  --tmpfs /run/hhub:rw,noexec,nosuid,uid=65534,gid=65534,mode=0700,size=1m \
  --tmpfs /run/hhub-worker:rw,nosuid,uid=65534,gid=65534,mode=0700,size=1m \
  -v smoke4-ws:/workspace \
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
    print(urllib.request.urlopen(req, timeout=240).read().decode())
except urllib.error.HTTPError as e:
    print("HTTP", e.code, e.read().decode()[:400])
except Exception as e:
    print("ERR", e)
PYEOF
}

echo "=== 0. toolchain presence + PATH ==="
post /exec '{"command":"echo PATH=$PATH; which python3 node go rustc cargo uv bash git rg jq 2>&1 | head -12","timeout_ms":5000}'

echo "=== 1. python: script into bin/, invoke by name in pipeline ==="
post /exec '{"command":"mkdir -p /workspace/bin && printf \"#!/usr/bin/env python3\\nimport sys\\nfor line in sys.stdin: print(line.strip().upper())\\n\" > /workspace/bin/shout && chmod +x /workspace/bin/shout && echo hello-world | shout","timeout_ms":10000}'

echo "=== 2. typescript: node strip-types single file ==="
post /exec '{"command":"printf \"const nm: string = process.argv[2] || \\\"ts-user\\\";\nfunction shout(s: string): string { return s.toUpperCase(); }\nconsole.log(shout(\\\"hi \\\" + nm));\n\" > /tmp/greet.ts && node --experimental-strip-types /tmp/greet.ts agent 2>&1 | grep -v Warning | tail -2 && cp /tmp/greet.ts /workspace/bin/greet.ts && node --experimental-strip-types /workspace/bin/greet.ts frombin 2>&1 | grep -v Warning | tail -1","timeout_ms":10000}'

echo "=== 3. go: multi-file microproject with go.mod ==="
post /exec '{"command":"mkdir -p /tmp/goproj && cd /tmp/goproj && printf \"module goproj\\n\\ngo 1.23\\n\" > go.mod && printf \"package main\\n\\nimport (\\\"fmt\\\"; \\\"goproj/internal/word\\\")\\n\\nfunc main() { fmt.Println(word.Shout(\\\"go-microproject\\\")) }\\n\" > main.go && mkdir -p internal/word && printf \"package word\\n\\nimport \\\"strings\\\"\\n\\nfunc Shout(s string) string { return strings.ToUpper(s) }\\n\" > internal/word/word.go && go build -o /workspace/bin/goproj . && goproj","timeout_ms":180000,"yield_ms":55000}'

echo "=== 4. rust: cargo project with offline dependency (agent experience) ==="
post /exec '{"command":"mkdir -p /tmp/rproj/src && cd /tmp/rproj && printf \"[package]\nname = \\\"rproj\\\"\nversion = \\\"0.1.0\\\"\nedition = \\\"2021\\\"\n\n[dependencies]\nanyhow = \\\"1\\\"\n\" > Cargo.toml && printf \"use anyhow::Result;\n\nfn main() -> Result<()> {\n    println!(\\\"rust-cargo-ok\\\");\n    Ok(())\n}\n\" > src/main.rs && echo CARGO_HOME=$CARGO_HOME && cargo build --offline --release 2>&1 | tail -2 && cp target/release/rproj /workspace/bin/ && rproj","timeout_ms":300000,"yield_ms":55000}'

echo "=== 5. cross-language pipeline ==="
post /exec '{"command":"echo data-one | shout | tr A-Z a-z | goproj 2>/dev/null; echo pipeline-rc=$?","timeout_ms":10000}'

echo "=== 6. offline installs: uv/pip/npm reality ==="
post /exec '{"command":"uv pip install --offline --no-index cowsay 2>&1 | tail -1; pip install --no-index pytest 2>&1 | tail -1; npm --version 2>&1 | tail -1; ls /usr/local/lib/node_modules 2>&1 | head -3","timeout_ms":30000}'

echo "=== 7. workspace persistence across execs ==="
post /exec '{"command":"ls /workspace/bin/ && echo state-persists","timeout_ms":5000}'

docker rm -f $C >/dev/null 2>&1
echo "=== SMOKE4 DONE ==="
