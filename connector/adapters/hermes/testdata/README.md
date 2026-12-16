# Hermes API 캡처 (testdata)

맥미니 `antee` 계정에서 `capture-hermes.sh`(`/Users/Shared/antee-workspace/`)로 받은 실제 응답이다. 파서·인코딩 테스트의 기준이며, 형식을 추측해서 고치지 않는다. 바뀌면 다시 캡처해서 교체한다.

- 출처: 2026-12-15~16 캡처 중 시나리오별 최신본. 확정 내용은 `PROTOCOL.md` §3.3.
- 모델: 앞쪽 캡처(status·chat·run-basic·run-stop·approval·session·responses)는 기본 모델(`gpt-6.2-sol`)과 도구 16종, clarify·model 캡처는 `gpt-6-luna`와 도구 3종(terminal·file·clarify). 이벤트 형식은 모델과 무관하다.
- 비밀값 없음: API 키는 요청 헤더로만 보내고 파일에 남기지 않는다. 추가 전 `grep -rE '[0-9a-f]{64}'`로 확인한다.

| 파일 | 내용 |
|---|---|
| `*.events.sse` | `GET /v1/runs/{id}/events` 원본 스트림 |
| `*.create.json` / `*.status.json` | `POST /v1/runs` 응답 / 최종 `GET /v1/runs/{id}` |
| `*.approval-request.json`, `*.clarify-request.json`, `run-clarify-5q.answer-N.request.json` | 서버가 200으로 받은 응답 본문 |
| `run-clarify-skip.answer-N.requests.jsonl` | 건너뛰기 후보(null → 400, `""` → 200) |
| `approval-invalid.*`, `clarify-invalid.*`, `model-bogus.*`, `models-noauth.*` | 에러 응답 |
| `*.sse` (chat-*), `responses-*` | Chat Completions·Responses API (대비책) |
