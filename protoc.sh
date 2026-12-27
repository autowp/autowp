#!/bin/bash

set -e

frontend_options=()
case "$*" in
  "" | --frontend-only)
    if [[ ! -x frontend/node_modules/.bin/protoc-gen-ng ]]; then
      echo "Missing frontend generator. Run: npm ci --prefix frontend --include=dev" >&2
      exit 1
    fi
    generated=$(mktemp -d)
    trap 'rm -rf -- "$generated"' EXIT
    frontend_options=(
      --plugin=protoc-gen-ng=frontend/node_modules/.bin/protoc-gen-ng
      --ng_opt=config=frontend/scripts/protoc-gen-ng.json
      --ng_out="$generated"
    )
    ;;
  --go-only) ;;
  *)
    echo "Usage: $0 [--go-only|--frontend-only]" >&2
    exit 2
    ;;
esac

# go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
# go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
# go get -u github.com/googleapis/googleapis@latest
# export PATH=$PATH:/home/dvp/go/go1.24.0/bin/:/home/dvp/go/bin

# api-linter -I=$GOPATH/pkg/mod/github.com/googleapis/googleapis@v0.0.0-20240823220356-a67e27687c1b/ \
#            -I=. \
#            spec.proto

common_options=(--fatal_warnings --proto_path=/usr/local/include --proto_path=.)
if [[ "$*" != --frontend-only ]]; then
  mkdir -p goautowp/api/pb
  protoc "${common_options[@]}" \
    --go_out=goautowp/api/pb --go_opt=paths=source_relative \
    --grpc-gateway_out=goautowp/api/pb --grpc-gateway_opt=paths=source_relative \
    --go-grpc_out=goautowp/api/pb --go-grpc_opt=paths=source_relative \
    spec.proto

  # Remove stubs generated at the old location to avoid duplicate descriptor registration.
  rm -f goautowp/spec.pb.go goautowp/spec_grpc.pb.go
fi

if ((${#frontend_options[@]})); then
  # The JSON gateway uses google.rpc.Code in error response bodies.
  protoc "${common_options[@]}" "${frontend_options[@]}" spec.proto google/rpc/code.proto
  node frontend/scripts/grpc-optional-fields.mjs "$generated"
fi
