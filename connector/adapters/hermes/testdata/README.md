# Hermes API 캡처 (testdata)

맥미니 `antee` 계정에서 `capture-hermes.sh`(`/Users/Shared/antee-workspace/`)로 받은 실제 응답이다. 파서·인코딩 테스트의 기준이며, 형식을 추측해서 고치지 않는다. 바뀌면 다시 캡처해서 교체한다.

- 출처: 2026-12-16 15:01 전체 재캡처(`fixtures/20261216-150102`, 전 시나리오 한 번에). 확정 내용은 `PROTOCOL.md` §3.3.
- 도구 목록: `toolsets.*`(`GET /v1/toolsets`, 24개 toolset·도구 68개, 꺼진 것 포함)·`skills.*`(`GET /v1/skills`, 42개)는 2026-12-17 09:55 캡처(`fixtures/20261217-095506`, 시나리오 `tools`, `capture-hermes.sh tools`). 문구 표(`connector/summary/tool-phrases.json`)가 모든 도구 이름을 덮는지 `TestPhraseTableCoversToolsets`가 본다. Hermes를 업데이트하면 다시 캡처한다.
- 모델: 전부 `gpt-6-luna`(run 본문 `model`), 도구 3종(terminal·file·clarify). 이벤트 형식은 모델과 무관하다.
- `chat-with-tool.sse`: 첫 본문 delta가 `"\n\n…"`로 시작하고, 모델이 `read_file`을 디렉터리 `.`에 호출한다. 두 번 캡처해도 같아서 Hermes·모델 동작으로 본다(캡처 오류 아님). 도구 결과는 Chat Completions 스트림에 오지 않고 `hermes.tool.progress`만 온다.
- 대화 제목: `title.*`는 2026-12-21 23:21 캡처(Hermes v1.0.4, `gpt-6-luna`). 새 session_id로 `POST /v1/runs`("오늘 날씨 이야기를 짧게 해줘") → 이벤트 스트림이 닫힌 뒤 0·1·2·3·5·8·13·20·30·45·60초에 `GET /api/sessions/{id}`(`title.poll.jsonl`, `after_s`·`elapsed_ms`·`http`·`body`). 실행 약 7초, 스트림이 닫힌 65ms 뒤 첫 조회에 이미 모델 제목("오늘 날씨 이야기 짧게 하기", 입력과 다름)이 있고 60초까지 바뀌지 않았다. 응답에 `title_source`는 없다. 실행 전 조회·없는 세션·지운 뒤 조회는 404 `session_not_found`(`title.before.*`·`title.unknown.*`·`title.after-delete.*`). 캡처 세션은 `DELETE /api/sessions/{id}`로 지웠다(`title.delete.*`). 이벤트 스트림에는 제목 이벤트가 없었다(모델이 위치가 담긴 날씨 도구를 불러서 스트림·`/v1/runs/{id}` 응답은 저장하지 않음).
- SOUL 온보딩: `soul-*`는 2026-12-22 캡처(Hermes 기본 프로필, `gpt-6-luna`, ADR-032·§14-33). 방법: 맥미니 `antee` 계정에서 `soul-capture.sh`(이 폴더에 둔 그대로)를 비대화형 셸(`HISTFILE=/dev/null`, `umask 077`)로 실행. 요청 본문은 `connector/soul/prompts/*.txt`로 만든 것과 같은 `instructions` + 구분자 데이터이고(`TestPromptsMatchCapture`가 대조), nonce는 고정값 `c4p7`. 입력은 **가짜 SOUL 글과 가짜 답**뿐이며 맥미니의 실제 `~/.hermes/SOUL.md`는 읽거나 바꾸지 않았다. 흐름: `POST /v1/runs`(새 `session_id` `antee-soulcap-<이름>`) → 이벤트 스트림 → 상태 폴링(승인·되묻기가 생기면 stop) → `GET /api/sessions/{id}` → `DELETE /api/sessions/{id}`. 캡처 세션은 모두 지웠고(`*.delete.json` 200) 맥미니 임시 폴더(`/tmp/soulcap`)도 지웠다. `hermes sessions refresh-prompts`는 state.db에 쓰는 부작용이 있어 실행하지 않았다(`--help`·소스만, DESIGN.md ADR-032 "캡처로 확정").
  - `soul-instructions`: `instructions`가 실제로 지켜지는지(답 `INSTRUCTIONS_OK`). `soul-analyze-partial`·`-full`·`-inject`: 분석(일부만 있음 / 4항목 모두 / 도구를 부르라는 주입 문장 → 도구 호출 없이 JSON만). `soul-draft-fresh`·`-merge`·`soul-revise`: 초안(답만으로 / 기존 글 + 답, 항목 밖 문단 유지 / 다시 쓰기). `soul-delete-unknown.*`: 없는 세션 삭제 404 `session_not_found`.
  - 세션 JSON은 `tool_call_count: 0`. 일회용 세션에도 Hermes가 제목을 만든다(보조 모델 호출).
- 비밀값 없음: API 키는 요청 헤더로만 보내고 파일에 남기지 않는다. 추가 전 `grep -rE '[0-9a-f]{64}'`로 확인한다.

| 파일 | 내용 |
|---|---|
| `*.events.sse` | `GET /v1/runs/{id}/events` 원본 스트림 |
| `*.create.json` / `*.status.json` | `POST /v1/runs` 응답 / 최종 `GET /v1/runs/{id}` |
| `*.approval-request.json`, `*.clarify-request.json`, `run-clarify-5q.answer-N.request.json` | 서버가 200으로 받은 응답 본문 |
| `run-clarify-skip.answer-N.requests.jsonl` | 건너뛰기 후보(null → 400, `""` → 200) |
| `approval-invalid.*`, `clarify-invalid.*`, `model-bogus.*`, `models-noauth.*` | 에러 응답 |
| `*.sse` (chat-*), `responses-*` | Chat Completions·Responses API (대비책) |
| `toolsets.json` / `skills.json` | 도구·스킬 목록 `{data:[{name,label,description,enabled,configured,tools}]}` / `{data:[{name,description,category}]}` (`*.headers.txt`·`*.status-code.txt`는 응답 헤더·상태 코드) |
| `soul-*.request.json` / `*.session.json` / `*.delete.json` | SOUL 분석·초안 요청 본문 / 실행 뒤 `GET /api/sessions/{id}` / `DELETE` 응답(`*.status-code.txt`는 상태 코드) |
| `title.session.json` | `GET /api/sessions/{id}` 마지막 응답 `{object:"hermes.session", session:{id, title, …}}` (`Client.SessionTitle`이 읽음) |
| `golden/<시나리오>.jsonl` | 위 캡처를 `Converter`로 바꾼 봉투 기대값(AG-UI·상태 레코드). 캡처가 아니라 테스트 기대값이다. `go test ./adapters/hermes -run Golden -update`로 재생성 후 눈으로 확인 |
