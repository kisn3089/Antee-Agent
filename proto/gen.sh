#!/bin/sh
# proto/의 JSON Schema에서 Go(connector/protocol)·Swift(AgentKit) 타입을 생성한다(ADR-006).
# 생성기는 표준 라이브러리만 쓰는 connector/cmd/protogen. 스키마를 고친 뒤 실행하고 생성 파일을 같이 커밋한다.
set -eu
cd "$(dirname "$0")/../connector"
go run ./cmd/protogen -root ..
