# AG-UI JSON Schema (고정 버전)

AG-UI 1.0이 공식 배포하는 JSON Schema를 수정 없이 그대로 둔다(ADR-006, `PROTOCOL.md` §2·§8). 고치지 않는다. 스펙이 바뀌면 새 버전 폴더를 추가하고 `PROTOCOL.md`에 변경 사항을 적는다.

| 파일 | 출처 |
|---|---|
| `1.0/schema.json` | https://ag-ui.com/spec/1.0/schema.json (`$id`. 실제로는 `https://docs.ag-ui.com/spec/1.0/schema.json`으로 301 리다이렉트) |

- 저장소 원본: https://github.com/ag-ui-protocol/ag-ui/blob/37332d4a9eb5095cb432ec042609ab3e1dd1d33f/docs/spec/1.0/schema.json
- 커밋: `37332d4a9eb5095cb432ec042609ab3e1dd1d33f` (2026-12-15)
- SHA-256: `4b5c93226838a0e72d88e6c5df20633c686c49fcb75d9be2815c6cbf9e48e71a` (2026-12-16 공식 주소에서 받은 파일과 같음)
- 형식: JSON Schema draft 2020-12, 정의는 `$defs/<이름>`(예: `RunFinishedEvent`)
- 라이선스: MIT (ag-ui-protocol/ag-ui)

스펙 주의(`schema-files.mdx`): 이 스키마는 작성·테스트용으로 엄격하다(`unevaluatedProperties: false`). 실제 수신 경로는 모르는 필드를 버리고 받아들여야 하므로, 이 스키마를 수신 검증기로 쓰지 않는다.

커넥터 Go 타입(`connector/protocol`)은 아직 손으로 쓴 것이고, `protocol_test.go`가 필드 이름을 이 파일과 대조한다.
