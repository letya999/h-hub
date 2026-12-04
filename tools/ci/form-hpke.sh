#!/bin/sh
set -eu

dir=services/ingress-gateway/internal/svc
packet=$(cat "$dir/form_hpke.js" "$dir/form_hpke_vectors.mjs" |
    docker run --rm -i --pull never --network none --cpus 1 --memory 96m --pids-limit 32 --entrypoint node hhub-terminal-worker:local --input-type=module)
go test -tags hhubformhpke -count=1 -run '^TestBrowserHPKEOpensInGo$' "./$dir" -args -hhub-js-form-ciphertext "$packet"
