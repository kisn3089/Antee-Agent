// Package summary는 도구 호출을 모바일에서 보일 짧은 한국어 진행 문구("폴더 제거 중...")로 바꾼다.
// 명령 원문은 길고 경로·인자가 들어 있어 타임라인 기본 표시·잠금 화면·푸시·워치에 쓰지 않는다(PROTOCOL.md §4.8).
// 커넥터에는 LLM이 없으므로 기본 구현은 규칙 표다. 나중에 로컬 모델 요약기로 바꿀 수 있게 계약 뒤에 둔다.
package summary

import (
	"path"
	"strings"
)

// Suffix는 모든 문구의 끝이다. 승인 문구는 이걸 떼고 "… 승인 필요"를 붙인다(Stem).
const Suffix = " 중..."

// Summarizer는 도구 호출 하나를 진행 문구로 바꾸는 계약이다. 계약 테스트: summarytest.Check (모든 구현이 같은 스위트를 돌린다).
// tool은 에이전트의 도구 이름(Hermes "terminal"·"read_file" …), input은 명령 원문 같은 미리보기(없으면 "").
// 문구: 비어 있지 않고, 24글자 이하 한 줄, 제어 문자 없음, Suffix로 끝남, input의 4글자 이상 조각을 담지 않음(경로·인자 유출 금지), 같은 입력엔 같은 출력.
type Summarizer interface {
	Summarize(tool, input string) string
}

// Default는 커넥터가 쓰는 요약기다. 구현을 바꿀 때 고치는 곳은 여기 한 곳이다.
func Default() Summarizer { return Rules{} }

// Stem은 문구에서 Suffix를 뗀 명사구다("폴더 제거 중..." → "폴더 제거").
func Stem(phrase string) string { return strings.TrimSuffix(phrase, Suffix) }

// Rules는 표 기반 기본 요약기다. 문구는 아래 표의 고정 문자열에서만 나오므로 input 조각이 섞일 수 없다.
type Rules struct{}

// 확인된 Hermes 도구 이름은 terminal·read_file·clarify(testdata 캡처)뿐이다. 나머지는 이름 조각으로 넓게 잡는다.
var tools = map[string]string{
	"read_file":  "파일 읽기",
	"write_file": "파일 작성",
	"patch":      "파일 수정",
	"clarify":    "질문",
}

// toolParts는 tools에 없을 때 이름에 이 조각이 들어 있는지 차례로 본다(순서가 우선순위).
var toolParts = []struct{ part, stem string }{
	{"image", "이미지 생성"},
	{"skill", "스킬 호출"},
	{"search", "검색"},
	{"browser", "웹 탐색"},
	{"web", "웹 탐색"},
	{"memory", "기억 정리"},
	{"speech", "음성 생성"},
	{"vision", "이미지 분석"},
	{"code", "코드 실행"},
	{"delegate", "작업 위임"},
	{"message", "메시지 작성"},
}

// commands는 터미널 명령의 첫 단어(경로 뺀 이름) → 명사구.
var commands = map[string]string{
	"rm": "파일 제거", "rmdir": "폴더 제거", "trash": "파일 제거",
	"mv": "파일 이동", "cp": "파일 복사", "rsync": "파일 동기화",
	"mkdir": "폴더 생성", "touch": "파일 생성",
	"ls": "폴더 확인", "find": "폴더 확인", "tree": "폴더 확인", "du": "폴더 확인", "pwd": "폴더 확인",
	"cat": "파일 확인", "head": "파일 확인", "tail": "파일 확인", "less": "파일 확인", "wc": "파일 확인", "stat": "파일 확인",
	"grep": "내용 검색", "rg": "내용 검색",
	"git":  "Git 작업",
	"curl": "다운로드", "wget": "다운로드",
	"open":      "앱 열기",
	"osascript": "앱 조작",
	"shortcuts": "단축어 실행",
	"python":    "스크립트 실행", "python3": "스크립트 실행", "node": "스크립트 실행", "deno": "스크립트 실행",
	"bun": "스크립트 실행", "ruby": "스크립트 실행", "perl": "스크립트 실행", "bash": "스크립트 실행", "sh": "스크립트 실행", "zsh": "스크립트 실행",
	"npm": "패키지 작업", "pnpm": "패키지 작업", "yarn": "패키지 작업", "pip": "패키지 작업", "pip3": "패키지 작업", "brew": "패키지 작업",
	"chmod": "권한 변경", "chown": "권한 변경",
	"kill": "프로세스 종료", "pkill": "프로세스 종료", "killall": "프로세스 종료",
	"tar": "압축 작업", "zip": "압축 작업", "unzip": "압축 작업",
	"ssh": "원격 작업", "scp": "원격 작업",
	"date": "날짜 확인",
}

// prefixes는 실제 명령 앞에 붙는 단어다. 건너뛰고 다음 단어를 본다(sudo의 -u 같은 옵션도 건너뜀).
var prefixes = map[string]bool{"sudo": true, "env": true, "nohup": true, "time": true, "exec": true, "command": true, "nice": true}

// setup은 그 자체로는 할 일이 아닌 명령이다. "cd x && rm …"이면 rm을 본다.
var setup = map[string]bool{"cd": true, "export": true, "set": true, "source": true, ".": true, "pushd": true}

func (Rules) Summarize(tool, input string) string {
	if tool == "terminal" {
		return command(input) + Suffix
	}
	if s, ok := tools[tool]; ok {
		return s + Suffix
	}
	lower := strings.ToLower(tool)
	for _, p := range toolParts {
		if strings.Contains(lower, p.part) {
			return p.stem + Suffix
		}
	}
	return "도구 실행" + Suffix
}

// command는 명령줄에서 처음 나오는 실제 명령을 찾아 명사구로 바꾼다. 모르면 "명령 실행".
// shortcut: 따옴표·이스케이프를 해석하지 않는다("echo 'a && rm'"을 rm으로 볼 수 있음), 표시 문구일 뿐이라 충분하다.
// 정확해야 하는 곳(권한 판단)에 쓰게 되면 셸 파서로 바꾼다.
func command(line string) string {
	for _, seg := range strings.FieldsFunc(line, func(r rune) bool { return strings.ContainsRune("&|;\n", r) }) {
		words := strings.Fields(seg)
		for len(words) > 0 && (prefixes[words[0]] || strings.HasPrefix(words[0], "-") || isAssign(words[0])) {
			if (words[0] == "-u" || words[0] == "-g") && len(words) > 1 {
				words = words[1:] // sudo -u <사용자>: 사용자 이름도 건너뜀
			}
			words = words[1:]
		}
		if len(words) == 0 || setup[words[0]] {
			continue
		}
		name := path.Base(words[0]) // /bin/rm → rm
		stem, ok := commands[name]
		if !ok {
			return "명령 실행"
		}
		if name == "rm" && recursive(words[1:]) {
			stem = "폴더 제거"
		}
		return stem
	}
	return "명령 실행"
}

// isAssign은 "FOO=bar" 같은 환경 변수 앞붙이인지 본다.
func isAssign(w string) bool {
	i := strings.IndexByte(w, '=')
	return i > 0 && !strings.ContainsAny(w[:i], "/-")
}

// recursive는 rm 인자에 -r·-R(-rf, -fr 등 묶음 포함)이나 --recursive가 있는지 본다.
func recursive(args []string) bool {
	for _, a := range args {
		if a == "--recursive" || len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.ContainsAny(a, "rR") {
			return true
		}
	}
	return false
}
