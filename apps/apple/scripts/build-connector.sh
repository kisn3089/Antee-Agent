#!/bin/sh
# 맥 앱에 넣을 커넥터 바이너리를 connector/ 소스에서 만든다(ADR-028). 결과: apps/apple/Vendor/connector (커밋하지 않음).
# arm64만: 서버 대상 맥(맥미니 등 Apple 실리콘)만 지원한다(TailscaleKit macOS 조각과 같은 이유, build-tailscalekit.sh).
# 사용: sh apps/apple/scripts/build-connector.sh  → 그다음 cd apps/apple && xcodegen generate
set -eu

ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
OUT="$ROOT/apps/apple/Vendor/connector"
VERSION="$(git -C "$ROOT" describe --always --dirty 2>/dev/null || echo dev)" # welcome의 connectorVersion

mkdir -p "$(dirname "$OUT")"
cd "$ROOT/connector"
# -trimpath: 바이너리에 이 맥의 소스 경로(사용자 이름 포함)를 넣지 않는다.
GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$OUT" ./cmd/connector
echo "완료: $OUT ($VERSION)"
