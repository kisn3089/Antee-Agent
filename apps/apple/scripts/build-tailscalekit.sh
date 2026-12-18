#!/bin/sh
# TailscaleKit.xcframework(기기 + 시뮬레이터)를 libtailscale 소스에서 만든다(ADR-025). 릴리스·Package.swift가 없어 직접 빌드한다.
# 결과: apps/apple/Vendor/TailscaleKit.xcframework (커밋하지 않음). 필요: Xcode, Go(libtailscale go.mod 버전).
# 사용: sh apps/apple/scripts/build-tailscalekit.sh  → 그다음 cd apps/apple && xcodegen generate
set -eu

# 고정 커밋(2026-12-07). 올릴 때는 이 값만 바꾼다. CI 캐시 키가 이 파일 해시라 자동으로 다시 빌드된다.
SHA=6e39932dde8ba75d13a79281cb0792d78e74e79f
# 앱 최소 버전(project.yml)과 같게. 업스트림 프로젝트는 18.1이지만 클라이언트 API는 17에서 돈다(Listener만 18).
IOS_TARGET=17.0

VENDOR="$(cd "$(dirname "$0")/.." && pwd)/Vendor"
OUT="$VENDOR/TailscaleKit.xcframework"
SRC="$VENDOR/libtailscale"

if [ -f "$OUT/.sha" ] && [ "$(cat "$OUT/.sha")" = "$SHA" ]; then
  echo "TailscaleKit.xcframework가 이미 $SHA 로 빌드돼 있다."
  exit 0
fi

mkdir -p "$VENDOR"
[ -d "$SRC/.git" ] || git clone --quiet https://github.com/tailscale/libtailscale "$SRC"
git -C "$SRC" fetch --quiet origin "$SHA"
git -C "$SRC" checkout --quiet --force "$SHA"
git -C "$SRC" clean -fdxq # 이전 SHA의 .a·build 폴더가 섞이지 않게

cd "$SRC/swift"
# swift/Makefile의 ios·ios-sim과 같되 최소 버전만 덮어쓴다(Makefile은 xcodebuild 인자를 넘기지 않는다).
build() { # $1 scheme, $2 destination
  xcodebuild build -quiet -scheme "$1" -derivedDataPath build -configuration Release -destination "$2" \
    CODE_SIGNING_ALLOWED=NO IPHONEOS_DEPLOYMENT_TARGET=$IOS_TARGET
}
(cd .. && make c-archive-ios c-archive-ios-sim)
build "TailscaleKit (iOS)" 'generic/platform=iOS'
build "TailscaleKit (Simulator)" 'generic/platform=iOS Simulator'

rm -rf "$OUT"
xcodebuild -create-xcframework \
  -framework build/Build/Products/Release-iphoneos/TailscaleKit.framework \
  -framework build/Build/Products/Release-iphonesimulator/TailscaleKit.framework \
  -output "$OUT"
echo "$SHA" > "$OUT/.sha"
echo "완료: $OUT"
