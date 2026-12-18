#!/usr/bin/env bash
# Pass the site-packages from a Linux amd64 Python 3.12 worker-only environment
# and the exported model directory. Run npm ci and npm run build in frontend first.
set -euo pipefail
umask 077
packages=$(realpath "${1:?path to worker site-packages}")
models=$(realpath "${2:?path to models}")
tag=${3:?local image tag}
cd "$(dirname "$0")/../.."
test -d frontend/build/_app/immutable
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work"/{src,image/{evidence,models,packages}}
cp -R cmd internal go.mod go.sum "$work/src/"
cp -R frontend/build/. "$work/src/internal/server/webui/"
(cd "$work/src" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "$work/image/rill" ./cmd/rill)
cp deploy/pilot/Dockerfile "$work/image/"
cp "$models"/{embed,rank}.{json,onnx} "$work/image/models/"
cp experiments/recall/evidence/*.py "$work/image/evidence/"
# Keep the exporter, model hub clients, environment files and caches off the server.
for name in numpy numpy.libs onnxruntime tokenizers packaging flatbuffers google; do
    cp -R "$packages/$name" "$work/image/packages/"
done
cp -R "$packages"/{numpy,onnxruntime,tokenizers,packaging,flatbuffers,protobuf}-*.dist-info "$work/image/packages/"
find "$work/image/packages" -type d -name __pycache__ -prune -exec rm -rf -- {} +
chmod -R a+rX "$work/image"/{models,packages,evidence}
docker build --network=none -t "$tag" "$work/image"
