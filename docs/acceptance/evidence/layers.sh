#!/bin/sh
set -eu
dir=$(dirname "$0")
for name in server web; do
  img="stone-links-$name:$1"
  docker image inspect --format '{{.Id}}' "$img"
  docker image save "$img" | docker run --rm -i --network none --read-only -v "$dir/layers.py:/scan.py:ro" python:3.13-alpine python3 -B /scan.py
done
