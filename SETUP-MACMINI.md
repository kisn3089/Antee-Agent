# 맥미니 초기 세팅 런북 (P0 준비)

- 작성: 2026-12-13
- 목표: 에이전트 전용 macOS 계정에 Hermes를 설치하고, API 서버를 켜서 **실제 응답을 캡처**한다. 이 캡처가 커넥터(P0) 개발의 기준 데이터가 된다.
- 소요: 2~3시간
- 전제: 맥미니 본인 계정 이름은 `inseong`. 다르면 명령어의 `inseong`을 바꿔서 실행한다.

이번에 **하지 않는 것:** 전체 디스크 접근 권한 부여, Network Extension, launchd 상시 서비스 등록, 커넥터 개발. 이 항목들은 P0·P3.5에서 한다.

---

## 0. 기본 준비 (본인 계정)

```bash
# macOS 최신 업데이트 후 진행

# 잠자기 방지, 정전 후 자동 재시작
sudo pmset -a sleep 0 disksleep 0
sudo pmset -a autorestart 1

# Homebrew와 git이 없다면
xcode-select --install
```

- **Tailscale:** 설치·로그인돼 있는지 확인하고, 관리 콘솔에서 맥미니의 tailnet 이름(예: `mac-mini`)을 기록해 둔다.
- **FileVault:** 켜두면 재부팅 후 자동 로그인이 안 되므로, 정전·업데이트 후에는 직접 로그인해야 한다(센서 브리지가 본인 계정 로그인을 필요로 함). 보안을 위해 켜두는 쪽을 권장하고, 재부팅 후 로그인을 운영 습관으로 삼는다.

## 1. 에이전트 전용 계정과 공유 작업 폴더

```bash
# 1) 표준(관리자 아님) 사용자 생성 — 비밀번호는 프롬프트로 입력
sudo sysadminctl -addUser antee-agent -fullName "Antee Agent" -password -

# 2) 공유 그룹 생성 후 두 계정 추가
sudo dseditgroup -o create antee
sudo dseditgroup -o edit -a inseong -t user antee
sudo dseditgroup -o edit -a antee-agent -t user antee

# 3) 공유 작업 폴더 생성
sudo mkdir -p /Users/Shared/antee-workspace/{inbox,outbox,scratch}
sudo chown -R antee-agent:antee /Users/Shared/antee-workspace
sudo chmod -R 2770 /Users/Shared/antee-workspace

# 4) 새로 생기는 파일도 그룹이 읽고 쓰도록 상속 ACL 추가
sudo chmod -R +a "group:antee allow list,add_file,search,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity,read,write,append,delete,file_inherit,directory_inherit" /Users/Shared/antee-workspace
```

**확인:**

```bash
dseditgroup -o checkmember -m inseong antee      # "yes inseong is a member of antee"
dseditgroup -o checkmember -m antee-agent antee
ls -le /Users/Shared/antee-workspace             # ACL 항목이 보여야 함
```

- 그룹 변경은 **새로 연 터미널**부터 반영된다.
- `antee-agent`로 GUI 로그인할 필요는 없다. 터미널에서 `sudo -iu antee-agent`로 전환해 쓴다.

## 2. Hermes 설치 (에이전트 계정)

```bash
sudo -iu antee-agent          # 에이전트 계정 셸로 전환
cd ~

# CLI만 설치 (Hermes Desktop 앱은 설치하지 않음)
curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash
source ~/.zshrc

hermes doctor
```

- 설정은 `~/.hermes/` 아래에 생긴다. 비밀값은 `~/.hermes/.env`, 일반 설정은 `~/.hermes/config.yaml`.

## 3. 모델 공급자 연결

```bash
hermes model
# → "ChatGPT or Codex Subscription" 선택 → 기기 코드 인증
```

- **ChatGPT Plus 구독으로 시작한다.** Hermes 문서 기준, Anthropic 구독 OAuth 연결은 Max 플랜 + 추가 사용 크레딧이 필요하다. Claude Pro로는 쓸 수 없고, Claude를 쓰려면 API 키(종량제)가 필요하다.
- Hermes는 컨텍스트 64K 이상 모델이 필요하다.

**대화 확인:**

```bash
hermes --tui
# 예: "현재 폴더의 파일 목록을 보여주고 오늘 날짜를 알려줘"
# 확인: 배너에 모델·공급자 표시 / 도구 사용(터미널 명령) / 여러 턴 대화
```

## 4. 작업 위치와 격리

```bash
# Hermes의 기본 작업 위치를 공유 작업 폴더로 (설정 키는 hermes config 도움말로 확인)
hermes config --help
```

- 에이전트 계정은 본인 계정의 홈 폴더(`/Users/inseong`)를 읽을 수 없다. `ls /Users/inseong/Documents`가 거부되는지 확인한다.
- 추가 격리(선택): Hermes 문서는 터미널 도구를 Docker 안에서 실행하는 방식을 권장한다. 맥미니에 이미 Docker가 있으므로 나중에 `hermes config set terminal.backend docker`로 켤 수 있다. 에이전트 계정의 Docker 사용 권한 설정이 필요하므로 이번에는 보류한다.

## 5. API 서버 켜기

```bash
# 에이전트 계정에서
KEY=$(openssl rand -hex 32)
cat >> ~/.hermes/.env <<EOF
API_SERVER_ENABLED=true
API_SERVER_KEY=$KEY
EOF
chmod 600 ~/.hermes/.env

hermes gateway
# 기대 출력: [API Server] API server listening on http://127.0.0.1:8642
```

- `API_SERVER_HOST`는 **바꾸지 않는다**(기본 127.0.0.1). 이 API는 터미널 명령을 포함한 Hermes의 모든 도구에 접근할 수 있으므로 외부에 열면 안 된다. 외부 접근은 나중에 커넥터(tsnet)가 맡는다.
- 상시 실행은 지금은 tmux나 Rex 세션으로 충분하다. launchd 등록은 P0 이후.

## 6. 응답 캡처 (가장 중요)

다른 터미널에서 에이전트 계정으로 전환해 실행한다.

```bash
sudo -iu antee-agent
KEY=$(grep '^API_SERVER_KEY=' ~/.hermes/.env | cut -d= -f2)
CAP=/Users/Shared/antee-workspace/scratch/hermes-capture
mkdir -p $CAP && cd $CAP

# 6-1. 상태 확인
curl -s http://127.0.0.1:8642/health | tee health.json
curl -s -H "Authorization: Bearer $KEY" http://127.0.0.1:8642/v1/capabilities | tee capabilities.json
curl -s -H "Authorization: Bearer $KEY" http://127.0.0.1:8642/v1/models | tee models.json

# 6-2. 도구 없는 짧은 대화 (스트리밍)
curl -sN http://127.0.0.1:8642/v1/chat/completions \
  -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"model":"hermes-agent","stream":true,"messages":[{"role":"user","content":"안녕, 한 문장으로 자기소개 해줘"}]}' \
  | tee chat-plain.sse

# 6-3. 도구를 쓰는 대화 (hermes.tool.progress 이벤트 확인용)
curl -sN http://127.0.0.1:8642/v1/chat/completions \
  -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"model":"hermes-agent","stream":true,"messages":[{"role":"user","content":"현재 폴더의 파일 목록을 보여주고 오늘 날짜를 알려줘"}]}' \
  | tee chat-tool.sse
```

**6-4. Runs API 캡처 (승인·질문 흐름 확인용)**
- 캡처는 스크립트로 한다: `sudo -iu antee bash /Users/Shared/antee-workspace/capture-hermes.sh [시나리오...]` → `fixtures/<날짜>-<시각>/`
- 시나리오: `status` `chat` `run` `approval`(once/deny + 잘못된 본문) `clarify`(텍스트 되묻기 → 후속 run) `clarifytool`(clarify 도구 → `/clarify`) `stop` `session`(같은/다른 session_id) `responses`(previous_response_id·conversation·스트림)
- 실행마다 session_id에 시각을 붙여 분리한다. 같은 값을 쓰면 이전 대화가 이어지기 때문이다.
- 승인 모드는 `~/.hermes/config.yaml`의 `approvals: mode: manual`. 기본값 `smart`는 `rm -rf`를 자동 승인했다.
- 확정된 형식은 `PROTOCOL.md` §3.3 확정 사항에 정리했다.

**캡처 결과물 정리:** 위 파일들을 나중에 `connector/adapters/hermes/testdata/`로 옮긴다. 각 파일 맨 위에 어떤 요청이었는지 메모를 남긴다.

## 7. 본인 계정에서 미리 해둘 것 (선택, 10분)

센서 브리지(P3.5)용 사전 설정이다. 지금 해두면 나중에 바로 테스트할 수 있다.

- 맥 메시지 앱에 같은 Apple ID로 로그인
- 아이폰: 설정 → 앱 → 메시지 → 문자 메시지 전달 → 맥미니 켜기
- iCloud에 메시지 켜기 (저장 공간 여유 확인)
- Mail 앱에 네이버 메일 추가: 네이버 메일 웹 → 환경설정 → POP3/IMAP 설정에서 IMAP/SMTP 사용, 2단계 인증 시 애플리케이션 비밀번호 발급
- 단축어 앱에 "Antee" 폴더 만들기

## 8. 완료 체크리스트

- [ ] `antee-agent` 계정, `antee` 그룹, 공유 작업 폴더 + ACL
- [ ] 에이전트 계정에서 본인 홈 폴더 접근이 거부됨
- [ ] `hermes --tui`에서 ChatGPT 구독 모델로 도구 사용 대화 성공
- [ ] `hermes gateway`가 127.0.0.1:8642에서 대기
- [x] 캡처: status, chat, run, approval, clarify(텍스트), stop, session, responses (2026-12-15)
- [ ] 캡처: clarifytool — API 세션에서 clarify 도구를 켠 뒤
- [ ] (선택) 메시지·문자 전달·Mail·Antee 단축어 폴더

다음 단계: Apple Developer 가입 없이 진행 가능한 P0 — 커넥터(Go) 뼈대에서 위 캡처를 재생하는 목 서버부터 만든다.
