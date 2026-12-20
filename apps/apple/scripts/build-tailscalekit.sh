#!/bin/sh
# TailscaleKit.xcframework(iOS 기기 + 시뮬레이터 + macOS arm64)를 libtailscale 소스에서 만든다(ADR-025). 릴리스·Package.swift가 없어 직접 빌드한다.
# 결과: apps/apple/Vendor/TailscaleKit.xcframework (커밋하지 않음). 필요: Xcode, Go(libtailscale go.mod 버전).
# 사용: sh apps/apple/scripts/build-tailscalekit.sh  → 그다음 cd apps/apple && xcodegen generate
set -eu

# 고정 커밋(2026-12-07). 올릴 때는 이 값만 바꾼다. CI 캐시 키가 이 파일 해시라 자동으로 다시 빌드된다.
SHA=6e39932dde8ba75d13a79281cb0792d78e74e79f
# 앱 최소 버전(project.yml)과 같게. 업스트림 프로젝트는 18.1이지만 클라이언트 API는 17에서 돈다(Listener만 18).
IOS_TARGET=17.0
# ts_omit_logtail: tsnet이 진단 로그를 log.tailscale.com으로 올리는 기능을 빌드에서 뺀다(ADR-025).
TAGS=ios,ts_omit_logtail
# macOS(ADR-028): 업스트림 최소 버전 15.0 그대로. arm64만: 서버·클라이언트 대상 맥(Apple 실리콘)만 지원하고 빌드 시간·크기를 반으로 줄인다.
MACOS_TARGET=15.0
STAMP="$SHA $TAGS $IOS_TARGET macos-arm64-$MACOS_TARGET" # 이 값이 바뀌면 다시 빌드한다

VENDOR="$(cd "$(dirname "$0")/.." && pwd)/Vendor"
OUT="$VENDOR/TailscaleKit.xcframework"
SRC="$VENDOR/libtailscale"

if [ -f "$OUT/.sha" ] && [ "$(cat "$OUT/.sha")" = "$STAMP" ]; then
  echo "TailscaleKit.xcframework가 이미 같은 설정($STAMP)으로 빌드돼 있다."
  exit 0
fi

mkdir -p "$VENDOR"
[ -d "$SRC/.git" ] || git clone --quiet https://github.com/tailscale/libtailscale "$SRC"
git -C "$SRC" fetch --quiet origin "$SHA"
git -C "$SRC" checkout --quiet --force "$SHA"
git -C "$SRC" clean -fdxq # 이전 SHA의 .a·build 폴더가 섞이지 않게

cd "$SRC/swift"
# swift/Makefile의 ios·ios-sim과 같되 태그·최소 버전만 바꾼다(Makefile은 태그·xcodebuild 인자를 넘기지 않는다).
build() { # $1 scheme, $2 destination
  xcodebuild build -quiet -scheme "$1" -derivedDataPath build -configuration Release -destination "$2" \
    CODE_SIGNING_ALLOWED=NO IPHONEOS_DEPLOYMENT_TARGET=$IOS_TARGET
}
# Go 정적 라이브러리는 Makefile 대신 직접 만든다: Makefile이 `-tags ios`를 고정해 태그를 더할 수 없다.
# 나머지 인자·결과 파일 이름은 Makefile과 같아서, xcodebuild 스킴이 make를 불러도 이미 있는 .a를 다시 만들지 않는다.
cd ..
CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="$PWD/swift/script/clangwrap-ios.sh" go build -ldflags -w -tags $TAGS -buildmode=c-archive -o libtailscale_ios.a
CGO_ENABLED=1 GOOS=ios GOARCH=arm64 CC="$PWD/swift/script/clangwrap-ios-sim-arm.sh" go build -ldflags -w -tags $TAGS -buildmode=c-archive -o libtailscale_ios_sim_arm64.a
CGO_ENABLED=1 GOOS=ios GOARCH=amd64 CC="$PWD/swift/script/clangwrap-ios-sim-x86.sh" go build -ldflags -w -tags $TAGS -buildmode=c-archive -o libtailscale_ios_sim_x86_64.a
lipo -create -output libtailscale_ios_sim.a libtailscale_ios_sim_x86_64.a libtailscale_ios_sim_arm64.a
# macOS: Makefile c-archive와 같은 결과 이름(libtailscale.a)·최소 버전 플래그, 태그만 ts_omit_logtail
MACOSX_DEPLOYMENT_TARGET=$MACOS_TARGET CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 \
  CGO_CFLAGS="-mmacos-version-min=$MACOS_TARGET" CGO_LDFLAGS="-mmacos-version-min=$MACOS_TARGET" \
  go build -tags ts_omit_logtail -buildmode=c-archive -o libtailscale.a
cd swift
build "TailscaleKit (iOS)" 'generic/platform=iOS'
build "TailscaleKit (Simulator)" 'generic/platform=iOS Simulator'
xcodebuild build -quiet -scheme "TailscaleKit (macOS)" -derivedDataPath build -configuration Release -destination 'generic/platform=macOS' \
  CODE_SIGNING_ALLOWED=NO ARCHS=arm64 MACOSX_DEPLOYMENT_TARGET=$MACOS_TARGET

rm -rf "$OUT"
xcodebuild -create-xcframework \
  -framework build/Build/Products/Release-iphoneos/TailscaleKit.framework \
  -framework build/Build/Products/Release-iphonesimulator/TailscaleKit.framework \
  -framework build/Build/Products/Release/TailscaleKit.framework \
  -output "$OUT"
echo "$STAMP" > "$OUT/.sha"
echo "완료: $OUT"
