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
- **FileVault:** 켜두면 재부팅 후 자동 로그인이 안 되므로, 정전·업데이트 후에는 직접 로그인해야 한다. 에이전트 계정(화면 세션)과 본인 계정(브리지) **둘 다** 로그인 상태여야 한다(DESIGN.md ADR-014). 보안을 위해 켜두는 쪽을 권장하고, 재부팅 후 로그인을 운영 습관으로 삼는다.

## 1. 에이전트 전용 계정과 공유 작업 폴더

```bash
# 1) 표준(관리자 아님) 사용자 생성 — 비밀번호는 프롬프트로 입력
sudo sysadminctl -addUser antee -fullName "Antee Agent" -password -

# 2) 공유 작업 폴더 생성 (본인 계정 소유)
#    별도 그룹은 만들지 않는다. 사용자 이름이 antee라 같은 이름의 그룹을 만들면 헷갈린다.
mkdir -p /Users/Shared/antee-workspace

# 3) antee 계정에 쓰기 권한을 상속 ACL로 준다 (새로 생기는 하위 폴더·파일에도 적용)
#    상속 ACL은 이후에 만든 항목에만 붙는다. 하위 폴더는 반드시 이 다음에 만든다.
sudo chmod +a "user:antee allow list,add_file,search,add_subdirectory,delete_child,readattr,writeattr,readextattr,writeextattr,readsecurity,file_inherit,directory_inherit" /Users/Shared/antee-workspace

# 4) 하위 폴더는 ACL 다음에 만든다
mkdir -p /Users/Shared/antee-workspace/scratch
```

- 예전 순서(폴더를 먼저 만들고 ACL 적용)로 이미 만들었다면 `ls -led /Users/Shared/antee-workspace/scratch`에 `inherited` 항목이 없다. 그 경우 `scratch`를 지우고 다시 만들거나, 위 `chmod +a`를 `scratch`에도 실행한다.

**확인:**

```bash
ls -led /Users/Shared/antee-workspace    # "0: user:antee allow ..." 항목이 보여야 함
```

- 파일 읽기·쓰기 권한이 빠진 것처럼 보이지만 macOS ACL은 디렉터리와 파일 권한이 같은 비트다. 하위 파일로 상속되면 `list`→`read`, `add_file`→`write`, `search`→`execute`, `add_subdirectory`→`append`로 보인다. 파일에서 `ls -le`로 `user:antee inherited allow read,write,execute,append,...`가 보이면 정상이다.

- 2~6단계의 CLI 작업은 터미널에서 `sudo -iu antee`로 전환해 해도 된다. 다만 computer use(브라우저·Final Cut 조작)에는 `antee`의 **GUI 로그인이 필요하다**(1-1).

### 1-1. 화면 세션 배치 (computer use용, DESIGN.md ADR-014)

에이전트 계정이 화면(콘솔)을 차지하고, 본인 계정은 뒤에서 로그인만 유지한다.

1. 시스템 설정 → 제어 센터 → **빠른 사용자 전환**을 메뉴 막대에 표시.
2. 본인 계정(`inseong`)으로 로그인한 상태에서 빠른 사용자 전환으로 `antee`에 로그인한다. `inseong`은 로그아웃하지 않는다(백그라운드 세션으로 남음).
3. `antee` 세션에서 처음 한 번:
   - Google Chrome을 설치하고, **에이전트 전용 데이터 폴더**로만 띄운다(DESIGN.md ADR-015). 기본 프로필은 쓰지 않는다. Chrome 136부터 기본 폴더에서는 자동화(원격 디버깅)가 막힌다.
     ```bash
     mkdir -p "$HOME/Library/Application Support/antee/chrome"
     open -na "Google Chrome" --args --user-data-dir="$HOME/Library/Application Support/antee/chrome"
     ```
     이 프로필에서는 Chrome 동기화(구글 계정 로그인)를 켜지 않고, 결제수단을 저장하지 않는다.
   - Final Cut 등 조작할 앱 실행 확인(App Store 구매 앱이 이 계정에서 열리는지 확인).
   - 시스템 설정 → 개인정보 보호 및 보안 → **화면 및 시스템 오디오 기록**, **기기 제어 및 데이터 접근**(예전 이름 "손쉬운 사용")에 에이전트(또는 이를 실행하는 터미널·바이너리)를 추가. 기기 제어 목록은 계정별이 아니라 맥 전체 설정이다. 표준 계정이라 추가할 때 관리자(`inseong`) 인증이 필요하다.
   - **화면이 잠기지 않게 한다.** 잠기면 에이전트는 잠금 화면만 보게 된다. 시스템 설정 → 잠금 화면에서 "디스플레이 끄기: 안 함", 화면 보호기는 터미널로 끈다. "암호 요구: 안 함"은 설정 창이 맞는 비밀번호도 거부한 적이 있어(2026-12-17) 터미널로 바꾼다.
     ```bash
     defaults -currentHost write com.apple.screensaver idleTime -int 0
     sysadminctl -screenLock off -password -     # antee 비밀번호 입력
     sysadminctl -screenLock status              # screenLock is off
     ```
     대가: 맥미니 앞에 앉은 사람은 `antee` 화면을 조작할 수 있다. 자리를 비울 때는 `pmset displaysleepnow`로 화면만 끈다(잠금 아님). 원격에서 깨울 때는 `caffeinate -u -t 1`.
4. 본인 계정에서 시스템 설정 → 일반 → 공유 → **화면 공유**를 켠다. 권한 허용 창처럼 클릭이 필요한 일을 tailnet으로 원격 처리할 수 있다. 모니터 없이 운용하면 해상도가 낮게 잡힐 수 있으니 화면 공유로 확인하고, 필요하면 더미 HDMI를 꽂는다. 화면은 `antee`에 둔다. 본인 계정으로 돌리면 `antee`가 백그라운드로 밀려 computer use가 멈춘다.
5. 재부팅 후 순서: `inseong` 로그인 → 빠른 사용자 전환으로 `antee` 로그인(화면은 `antee`에 둔다).

**확인:**

```bash
# antee GUI 세션의 터미널에서
screencapture -x /Users/Shared/antee-workspace/scratch/screen-test.png   # 검은 화면이 아니어야 함
who   # console에 antee, inseong은 백그라운드 세션으로 보여야 함
```

### 1-2. (선택, P3.7 ② 이후) 1Password 공급자 (DESIGN.md ADR-015)

기본 계정 공유는 아이폰 보안 입력 카드라 이 단계 없이도 동작한다. 1Password를 붙일 때만 한다. 토큰은 `antee`가 아니라 **브로커 계정**에 둔다(위치는 DESIGN.md §14-15).

1Password 유료 요금제가 필요하다(무료 요금제 없음).

1. 본인 1Password에서 **"Antee Agent" 보관함**을 만들고, 에이전트가 써도 되는 사이트 로그인만 넣는다. OTP(2단계 인증 코드)는 넣지 않는다.
2. 1Password.com → 개발자 → **서비스 계정**을 만들고 "Antee Agent" 보관함에 **읽기 권한만** 준다. 토큰은 한 번만 보이니 바로 다음 단계에서 저장한다.
3. **보류 (DESIGN.md §14-15):** 아래처럼 토큰을 `antee` 키체인에 두면, 같은 계정에서 도는 Hermes의 터미널 도구가 `security find-generic-password`로 토큰을 꺼내 보관함 전체를 읽을 수 있다. 토큰 보관 위치가 정해질 때까지 이 단계는 실행하지 않는다. 아래는 동작 확인용 기록이다.
   ```bash
   security add-generic-password -a antee -s antee-op-token -w   # 프롬프트에 토큰 붙여넣기
   OP_SERVICE_ACCOUNT_TOKEN=$(security find-generic-password -a antee -s antee-op-token -w) \
     op item list --vault "Antee Agent"     # 넣은 항목만 보여야 함
   ```
4. 개인 보관함 항목이 보이지 않는지 확인한다(서비스 계정은 기본 개인 보관함에 접근할 수 없다).

## 2. Hermes 설치 (에이전트 계정)

```bash
sudo -iu antee          # 에이전트 계정 셸로 전환
cd ~

# CLI만 설치 (Hermes Desktop 앱은 설치하지 않음)
curl -fsSL https://hermes-agent.nousresearch.com/install.sh | bash
source ~/.zshrc

hermes doctor
```

- 설정은 `~/.hermes/` 아래에 생긴다. 비밀값은 `~/.hermes/.env`, 일반 설정은 `~/.hermes/config.yaml`.

**PATH 초기화 (설치 직후, 에이전트 계정에서):** 본인 계정 터미널에서 `sudo -iu antee`로 들어가면 본인 계정의 PATH(`/Users/inseong/.nvm/...` 등)가 그대로 따라온다. 그 셸에서 게이트웨이나 에이전트를 띄우면 에이전트도 그 경로를 쓴다. `~/.zprofile` 맨 위에서 PATH를 고정한다.

```bash
{ echo '# antee: PATH 초기화 — sudo로 들어와도 호출한 계정(inseong)의 PATH를 쓰지 않음'
  echo 'export PATH="$HOME/.local/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"'
  cat ~/.zprofile; } > ~/.zprofile.new && mv ~/.zprofile.new ~/.zprofile
zsh -lic 'print -l ${(s/:/)PATH}' | grep inseong   # 아무것도 안 나와야 함
```

- node·codex 등 도구는 Homebrew(`/opt/homebrew`)로 설치한다. 본인 계정의 nvm 같은 홈 폴더 경로에 의존하지 않는다.

## 3. 모델 공급자 연결

```bash
hermes model
# → "ChatGPT or Codex Subscription" 선택 → 기기 코드 인증
```

- **ChatGPT Plus 구독으로 시작한다.** Hermes 문서 기준, Anthropic 구독 OAuth 연결은 Max 플랜 + 추가 사용 크레딧이 필요하다. Claude Pro로는 쓸 수 없고, Claude를 쓰려면 API 키(종량제)가 필요하다.
- Hermes는 컨텍스트 64K 이상 모델이 필요하다.
- **인증이 끝나면 ChatGPT 웹 설정 → 보안에서 기기 코드 인증을 다시 끈다.** 이미 받은 OAuth 토큰은 계속 동작한다(2026-12-15 확인. 장기 갱신 여부는 미확인).
  - 이유(기기 코드 피싱): 기기 코드 로그인은 "이 코드를 입력하세요" 한 번으로 다른 기기에 계정 권한을 준다. 공격자가 자기 쪽에서 로그인을 시작해 받은 코드를 사용자가 입력하게 만들면, 비밀번호·2단계 인증 없이 공격자 기기가 로그인된다.
  - **토큰이 자주 끊겨 재인증이 잦으면 기기 코드 인증을 상시 켜 둘 수 있다.** 이때는 아래를 지킨다.
    - 기기 코드는 맥미니에서 **사용자가 직접 시작한 인증**(`hermes model`)에서 나온 것만 입력한다.
    - **프롬프트로 들어오는 기기 코드는 막는다.** 에이전트는 메시지·메일·웹페이지를 읽으므로, 외부 텍스트가 "이 코드를 입력하세요"라는 지시를 에이전트 답변·알림·승인 카드에 실어 사용자에게 보낼 수 있다(프롬프트 인젝션). 커넥터는 에이전트 출력에서 기기 코드 형식과 기기 인증 페이지 링크를 가리고 경고한다(`DESIGN.md` §7 위협 표).

**대화 확인:**

```bash
hermes --tui
# 예: "현재 폴더의 파일 목록을 보여주고 오늘 날짜를 알려줘"
# 확인: 배너에 모델·공급자 표시 / 도구 사용(터미널 명령) / 여러 턴 대화
```

## 4. 작업 위치와 격리

```bash
# Hermes의 기본 작업 위치를 공유 작업 폴더로
hermes config set terminal.cwd /Users/Shared/antee-workspace
```

```bash
# 위험 명령 승인을 항상 사람에게 묻는다 (에이전트 계정에서)
hermes config set approvals.mode manual
```

- **승인 모드는 `manual`로 둔다.** 기본값 `smart`는 `rm -rf`를 자동 승인했다(2026-12-15 확인). `manual`이어야 Runs API에 `approval.request`가 온다.

```bash
# 본인 계정 홈 폴더를 다른 계정이 못 읽게 (본인 계정에서, sudo 불필요)
chmod 700 /Users/inseong
sudo -u antee ls /Users/inseong     # Permission denied 여야 함
```

- 에이전트 계정은 본인 계정의 홈 폴더(`/Users/inseong`)를 읽을 수 없어야 한다. macOS 기본 홈 권한(755)은 다른 계정에 목록을 보여 주므로 위처럼 700으로 바꾼다.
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

**상시 실행 (Hermes 내장 LaunchAgent, 에이전트 계정에서):** Hermes가 제공하는 서비스 설치 명령을 쓴다. `~/Library/LaunchAgents/ai.hermes.gateway.plist`를 만들고 `gui/<uid>` 도메인(`LimitLoadToSessionType=Aqua`)에 올린다. `antee`의 화면 세션 안에서 돌기 때문에 computer use(브라우저·Final Cut)가 화면과 권한을 쓸 수 있다. PATH(Hermes 도구·cua-driver·Homebrew)와 재시작 정책도 Hermes가 관리한다. 대가: `antee`가 로그인돼 있어야 뜬다(ADR-014상 어차피 로그인 상태).

```bash
hermes gateway install --start-now --start-on-login
# plist의 WorkingDirectory는 ~/.hermes이므로 에이전트 터미널 시작 위치를 공유 작업 폴더로 고정한다.
# 그대로 두면(terminal.cwd: ".") 에이전트가 .env가 있는 ~/.hermes에서 시작한다.
hermes config set terminal.cwd /Users/Shared/antee-workspace
hermes gateway restart
```

| 하려는 일 | 명령 (에이전트 계정) |
|---|---|
| 상태 | `curl -s localhost:8642/health`, `hermes gateway status`, `hermes gateway service-status` |
| 재시작 (설정 변경 후) | `hermes gateway restart` |
| 중지 / 시작 | `hermes gateway stop` / `hermes gateway start` |
| 제거 | `hermes gateway uninstall` |
| 로그 | `tail -f ~/.hermes/logs/gateway.log` (`gateway.error.log`) |

- 예전 런북의 LaunchDaemon(`/Library/LaunchDaemons/com.antee.hermes-gateway.plist`)으로 띄웠다면 먼저 내리고 지운다(본인 계정): `sudo launchctl bootout system/com.antee.hermes-gateway && sudo rm /Library/LaunchDaemons/com.antee.hermes-gateway.plist`. LaunchDaemon은 `UserName=antee`여도 화면(Aqua) 세션 밖에서 돌아 computer use가 안 된다(2026-12-17 전환).

- 터미널에서 직접 `hermes gateway`를 띄워 시험할 때는 데몬을 먼저 중지한다(포트 8642 충돌).

**5-1. API 세션에서 되묻기(clarify) 켜기 (에이전트 계정에서):** API 서버의 기본 툴셋 `hermes-api-server`는 clarify 도구를 뺀다. 켜야 실행 중 질문이 `clarify.request`로 오고 앱에서 답할 수 있다. 대기 시간은 승인과 같은 300초로 늘린다(기본 90초는 폰 푸시로 답하기에 짧다).

```bash
hermes tools enable clarify --platform api_server
hermes config set agent.clarify_timeout 300
hermes tools list --platform api_server | grep clarify   # ✓ enabled
hermes gateway restart
```

**5-2. 구축 단계 도구 줄이기 (에이전트 계정에서):** 켜진 도구 설명이 요청마다 입력 토큰으로 나간다. 2026-12-16 측정: 한 단어 답변 run 1회 입력 토큰이 도구 16종일 때 14,490 → 3종일 때 4,238(약 71% 감소). 구축 단계에는 `terminal`·`file`·`clarify`만 남긴다. `memory`를 끄면 세션을 넘어 기억이 남지 않아 테스트 결과가 이전 실행에 영향받지 않는다.

```bash
for t in browser code_execution connections cronjob delegation image_gen memory mobile_device session_search skills todo vision web; do
  hermes tools disable "$t" --platform api_server
done
# 다시 켜기: hermes tools enable <이름> --platform api_server  → hermes gateway restart
```

## 6. 응답 캡처 (가장 중요)

다른 터미널에서 에이전트 계정으로 전환해 실행한다.

```bash
sudo -iu antee
# 키는 명령줄 인자로 넘기지 않는다(ps로 다른 계정에 보임) → 600 권한 헤더 파일로 넘긴다
H=$(mktemp) && chmod 600 "$H"
trap 'rm -f "$H"' EXIT INT TERM   # Ctrl-C·오류·셸 종료 때도 키 파일을 지운다
printf 'Authorization: Bearer %s\n' "$(grep '^API_SERVER_KEY=' ~/.hermes/.env | cut -d= -f2-)" > "$H"
CAP=/Users/Shared/antee-workspace/scratch/hermes-capture
mkdir -p $CAP && cd $CAP

# 6-1. 상태 확인
curl -s http://127.0.0.1:8642/health | tee health.json
curl -s -H @"$H" http://127.0.0.1:8642/v1/capabilities | tee capabilities.json
curl -s -H @"$H" http://127.0.0.1:8642/v1/models | tee models.json

# 6-2. 도구 없는 짧은 대화 (스트리밍)
curl -sN http://127.0.0.1:8642/v1/chat/completions \
  -H @"$H" -H "Content-Type: application/json" \
  -d '{"model":"hermes-agent","stream":true,"messages":[{"role":"user","content":"안녕, 한 문장으로 자기소개 해줘"}]}' \
  | tee chat-plain.sse

# 6-3. 도구를 쓰는 대화 (hermes.tool.progress 이벤트 확인용)
curl -sN http://127.0.0.1:8642/v1/chat/completions \
  -H @"$H" -H "Content-Type: application/json" \
  -d '{"model":"hermes-agent","stream":true,"messages":[{"role":"user","content":"현재 폴더의 파일 목록을 보여주고 오늘 날짜를 알려줘"}]}' \
  | tee chat-tool.sse

rm -f "$H"   # 끝나면 헤더 파일 삭제
```

**6-4. Runs API 캡처 (승인·질문 흐름 확인용)**
- 캡처는 스크립트로 한다: `sudo -iu antee bash /Users/Shared/antee-workspace/capture-hermes.sh [시나리오...]` → `fixtures/<날짜>-<시각>/`
- 시나리오: `status` `chat` `run` `approval`(once/deny + 잘못된 본문) `clarify`(텍스트 되묻기 → 후속 run) `clarifytool`(clarify 도구 → `/clarify`) `stop` `session`(같은/다른 session_id) `responses`(previous_response_id·conversation·스트림)
- 실행마다 session_id에 시각을 붙여 분리한다. 같은 값을 쓰면 이전 대화가 이어지기 때문이다.
- **캡처는 작은 모델로 돌린다**(기본 `gpt-6-luna`, run 본문 `model`로 지정). 바꾸려면 `HERMES_TEST_MODEL=<모델>`. 각 결과 폴더의 `_model.txt`에 쓴 모델이 남는다.
- API 키는 curl에 `-H @파일`(600 권한 임시 파일)로 넘긴다. 명령줄 인자로 넘기면 `ps`로 다른 계정에서 보인다.
- 승인 모드는 `~/.hermes/config.yaml`의 `approvals: mode: manual`. 기본값 `smart`는 `rm -rf`를 자동 승인했다.
- 확정된 형식은 `PROTOCOL.md` §3.3 확정 사항에 정리했다.

**캡처 결과물 정리:** 위 파일들을 나중에 `connector/adapters/hermes/testdata/`로 옮긴다. 각 파일 맨 위에 어떤 요청이었는지 메모를 남긴다.

## 7. 본인 계정에서 미리 해둘 것 (선택, 10분)

브리지(P3.5)용 사전 설정이다. 지금 해두면 나중에 바로 테스트할 수 있다.

- 맥 메시지 앱에 같은 Apple ID로 로그인
- 아이폰: 설정 → 앱 → 메시지 → 문자 메시지 전달 → 맥미니 켜기
- iCloud에 메시지 켜기 (저장 공간 여유 확인)
- Mail 앱에 네이버 메일 추가: 네이버 메일 웹 → 환경설정 → POP3/IMAP 설정에서 IMAP/SMTP 사용, 2단계 인증 시 애플리케이션 비밀번호 발급
- 단축어 앱에 "Antee" 폴더 만들기

## 8. 완료 체크리스트

- [ ] `antee` 계정, 공유 작업 폴더 + `user:antee` ACL
- [ ] 에이전트 계정에서 본인 홈 폴더 접근이 거부됨
- [ ] `antee` 화면 세션 + 화면 기록·기기 제어 권한, 화면 잠금 끔, 화면 공유 켬, 본인 계정은 백그라운드 로그인 유지 (1-1)
- [ ] 에이전트 전용 Chrome 데이터 폴더 (1-1). 1Password 공급자는 선택 (1-2, P3.7 ② 이후)
- [ ] `hermes --tui`에서 ChatGPT 구독 모델로 도구 사용 대화 성공
- [ ] `hermes gateway`가 127.0.0.1:8642에서 대기 (Hermes LaunchAgent `ai.hermes.gateway`, `terminal.cwd` = 공유 작업 폴더)
- [ ] antee 셸 PATH에 `/Users/inseong` 경로 없음, `approvals.mode: manual`, clarify 켜짐(300초)
- [ ] 기기 코드 인증 다시 끔
- [x] 캡처: status, chat, run, approval, clarify(텍스트), stop, session, responses (2026-12-15)
- [x] 캡처: clarifytool — clarify 도구 켠 뒤 (2026-12-16)
- [ ] (선택) 메시지·문자 전달·Mail·Antee 단축어 폴더

다음 단계: Apple Developer 가입 없이 진행 가능한 P0 — 커넥터(Go) 뼈대에서 위 캡처를 재생하는 목 서버부터 만든다.

---

## 9. 기존 Hermes 사용자 설치 (P1.5, DESIGN.md ADR-017)

위 1~8단계는 두 계정 구조를 처음부터 만드는 개발용 런북이다. 이미 본인 계정에서 Hermes를 쓰고 있다면 아래 두 명령으로 끝난다. **설계 단계 문서이며 아직 구현 전이다.**

```bash
brew install <tap>/antee     # tap 이름 미정 (DESIGN.md §14-17)
antee setup                  # Hermes가 도는 계정에서, sudo 없이
```

`antee setup`이 하는 일 (다시 실행해도 안전, 이미 된 단계는 확인만):

1. **탐지:** `hermes` 실행 파일 → `HERMES_HOME`(없으면 `~/.hermes`)의 `.env` → `GET /health`(`platform`·`version`) → `GET /v1/capabilities`.
2. **호환 확인:** 버전 하한과 필수 기능 플래그(Runs·이벤트 SSE·승인·중지). 모자라면 이유를 보여 주고 멈춘다.
3. **Hermes 설정 (동의할 때만):** 바꿀 내용을 보여 주고 묻는다 → `.env`·`config.yaml`을 `~/.antee/backup/<시각>/`에 백업 → `API_SERVER_ENABLED=true`, 키가 없을 때만 새로 생성 → `approvals.mode: manual` 제안, `agent.clarify_timeout: 300`(킬 스위치가 280초에 먼저 정리하므로 필수, PROTOCOL.md §6) → 게이트웨이 재시작(launchd 작업이면 자동, 아니면 안내 후 `/health` 대기). `API_SERVER_HOST`가 `127.0.0.1`이 아니면 멈춘다.
4. **키 복사:** `~/.antee/secrets/hermes.key`(0600). 화면·로그·명령줄 인자·plist에 키를 쓰지 않는다.
5. **tsnet 로그인:** 터미널에 인증 링크와 QR → 폰으로 로그인. 로그인한 tailnet 사용자가 기본 허용 사용자가 된다.
6. **상시 실행:** `~/Library/LaunchAgents/com.antee.connector.plist` 등록.
7. **앱 페어링:** QR(노드 이름 + 10분·1회용 토큰)을 Antee 앱으로 찍는다. 나중에 기기를 더 붙일 때는 `antee pair`.

**단일 계정 모드:** 이렇게 설치하면 대화·상태·승인과 공유 작업 폴더 보기만 켜진다. 메시지·캘린더 등 사용자 데이터, 계정 로그인 대행(브로커), 화면 조작(computer use), 네트워크 필터는 앱에 "두 계정 구조로 전환하면 켤 수 있음"으로 보인다. 이 모드의 Hermes는 Antee와 상관없이 본인 홈 폴더에 접근할 수 있다(기존과 같음).

| 하려는 일 | 명령 |
|---|---|
| 상태 점검 | `antee setup` (다시 실행) |
| 두 계정 구조로 전환 | `antee setup --split` (sudo 필요. 에이전트 계정 생성 → 그 계정에 Hermes 새로 설치·모델 재인증 → 커넥터 상태 이전, 재페어링 없음 → 본인 계정 API 서버 설정 원복. 본인 `~/.hermes`의 세션·메모리·자격 증명은 옮기지 않음) |
| 제거 | `antee uninstall` → `brew uninstall antee` (LaunchAgent 해제 → tailnet 노드 로그아웃 → 키 파일 삭제 → `.env`·`config.yaml` 백업 복원. 설치 후 고친 파일이면 차이를 보여 주고 묻는다. `--purge`면 `~/.antee`도 삭제) |
