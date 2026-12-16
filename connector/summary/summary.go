// Package summary는 도구 호출을 모바일에서 보일 짧은 한국어 진행 문구("폴더 제거 중...")로 바꾼다.
// 명령 원문은 길고 경로·인자가 들어 있어 타임라인 기본 표시·잠금 화면·푸시·워치에 쓰지 않는다(PROTOCOL.md §4.8).
// 커넥터에는 LLM이 없으므로 기본 구현은 규칙 표다. 나중에 로컬 모델 요약기로 바꿀 수 있게 계약 뒤에 둔다(DESIGN.md §14).
package summary

import (
	"path"
	"slices"
	"strings"
)

// Suffix는 모든 문구의 끝이다. 승인 문구는 이걸 떼고 "… 승인 필요"를 붙인다(Stem).
const Suffix = " 중..."

// Generic은 확신할 수 없는 명령의 명사구다. Sure=false인 요약은 이 문구를 쓴다.
const Generic = "명령 실행"

// Phrases는 요약기가 낼 수 있는 명사구 전체(공개 어휘)다. 모든 구현의 문구는 Stem이 여기 들어 있어야 한다:
// 어휘가 고정이라 경로·인자 같은 원문 조각이 구조적으로 섞일 수 없다(summarytest가 검사).
var Phrases = []string{
	Generic, "도구 실행",
	"파일 읽기", "파일 작성", "파일 수정", "파일 제거", "폴더 제거", "파일 이동", "파일 복사", "파일 동기화",
	"폴더 생성", "파일 생성", "폴더 확인", "파일 확인", "내용 검색", "Git 작업", "다운로드",
	"앱 열기", "앱 조작", "단축어 실행", "스크립트 실행", "패키지 작업", "권한 변경", "프로세스 종료",
	"압축 작업", "원격 작업", "날짜 확인", "질문",
	"이미지 생성", "스킬 호출", "검색", "웹 탐색", "기억 정리", "음성 생성", "이미지 분석", "코드 실행", "작업 위임", "메시지 작성",
}

// Summarizer는 도구 호출 하나를 진행 문구로 바꾸는 계약이다. 계약 테스트: summarytest.Check (모든 구현이 같은 스위트를 돌린다).
// tool은 에이전트의 도구 이름(Hermes "terminal"·"read_file" …), input은 명령 원문 같은 미리보기(없으면 "").
// phrase: Stem(phrase)가 Phrases 안에 있고 Suffix로 끝남, 같은 입력엔 같은 출력.
// sure: 문구가 명령이 하는 일 전체를 빠짐없이 말한다고 확신할 때만 true. false면 phrase는 Generic이고,
// 앱 승인 시트는 명령 원문을 펼쳐서 보여 준다(요약만 보고 승인하게 하지 않음).
type Summarizer interface {
	Summarize(tool, input string) (phrase string, sure bool)
}

// Default는 커넥터가 쓰는 요약기다. 기본 구현을 바꿀 때 고치는 곳은 여기 한 곳이다.
func Default() Summarizer { return Rules{} }

// Stem은 문구에서 Suffix를 뗀 명사구다("폴더 제거 중..." → "폴더 제거").
func Stem(phrase string) string { return strings.TrimSuffix(phrase, Suffix) }

// IsPhrase는 stem이 공개 어휘에 있는지 본다.
func IsPhrase(stem string) bool { return slices.Contains(Phrases, stem) }

// Rules는 표 기반 기본 요약기다. 문구는 아래 표의 고정 문자열(⊂ Phrases)에서만 나온다.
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

// commands는 터미널 명령 이름(경로 뺀 것) → 명사구. 여기 없는 명령은 Generic, sure=false.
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

// prefixes는 실제 명령 앞에 붙는 래퍼와, 값을 하나 받는 옵션 글자다(sudo -u 사용자, nice -n 10, env -u 변수).
// 옵션 묶음(-iu)은 마지막 글자로 본다.
var prefixes = map[string]string{"sudo": "ugCDhprtU", "env": "uSP", "nice": "n", "nohup": "", "time": "", "command": "", "exec": ""}

// unsafe는 한 명령줄에 여러 명령·치환·리다이렉트를 만드는 셸 문법이다. 하나라도 있으면 요약을 확신하지 않는다.
// shortcut: 따옴표 안의 글자도 위험 문법으로 본다(echo 'a;b'도 sure=false), 보수적으로 틀리는 쪽이라 둔다.
const unsafe = "&;|\n\r$`()<>{}"

// indirect는 인자로 받은 명령을 실행하는 명령이다(xargs rm, find -exec rm …): 첫 단어로 일을 알 수 없다.
var indirect = map[string]bool{"xargs": true, "eval": true, "watch": true, "parallel": true}

func (Rules) Summarize(tool, input string) (string, bool) {
	if tool == "terminal" {
		stem, sure := command(input)
		return stem + Suffix, sure
	}
	if s, ok := tools[tool]; ok {
		return s + Suffix, true
	}
	lower := strings.ToLower(tool)
	for _, p := range toolParts {
		if strings.Contains(lower, p.part) {
			return p.stem + Suffix, true
		}
	}
	return "도구 실행" + Suffix, true // 도구 이름을 모를 뿐 명령 원문을 숨기는 것은 아니다
}

// command는 단순 명령(셸 문법 없는 한 명령) 하나의 이름으로 명사구를 고른다. 그 밖은 (Generic, false).
func command(line string) (string, bool) {
	if strings.ContainsAny(line, unsafe) {
		return Generic, false
	}
	words := strings.Fields(line)
	for len(words) > 0 {
		vals, wrapper := prefixes[words[0]]
		if !wrapper && !isAssign(words[0]) {
			break
		}
		words = words[1:]
		// 래퍼의 옵션을 건너뛴다. 값을 받는 옵션이면 값도 건너뛴다.
		for wrapper && len(words) > 0 && strings.HasPrefix(words[0], "-") {
			flag := words[0]
			words = words[1:]
			if !strings.Contains(flag, "=") && len(words) > 0 && strings.ContainsRune(vals, rune(flag[len(flag)-1])) {
				words = words[1:]
			}
		}
	}
	if len(words) == 0 {
		return Generic, false
	}
	name := path.Base(words[0]) // /bin/rm → rm
	stem, ok := commands[name]
	if !ok || indirect[name] {
		return Generic, false
	}
	switch {
	case name == "rm" && recursive(words[1:]):
		stem = "폴더 제거"
	case name == "find" && slices.ContainsFunc(words[1:], func(w string) bool {
		return w == "-delete" || strings.HasPrefix(w, "-exec") || strings.HasPrefix(w, "-ok")
	}):
		return Generic, false // find -delete/-exec는 "확인"이 아니다
	}
	return stem, true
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
