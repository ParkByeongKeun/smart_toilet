package serial

import (
	"bytes"
	"fmt"
	"strings"

	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/transform"
)

// Protocol2Options 정의: 문서화된 텍스트 기반 전광판 명령을 구성하기 위한 옵션
type Protocol2Options struct {
	PX         int              // 글자 시작 X (dot)
	PY         int              // 글자 시작 Y (dot)
	Effect     int              // ACT: 효과 (0 = 없음)
	Color      int              // CR: 색상 (0~7, 기본 2=YELLOW)
	Font       int              // FT: 폰트 번호
	Speed      int              // SPEED: 효과 속도 (ms 단위)
	Repeat     int              // REPEAT: 반복 횟수 (255 무한)
	Wait       int              // WAIT: 화면 정지 (100ms 단위)
	Brightness int              // BRIGHT: 1~100 (COMON 상태에서만 적용)
	Reset      bool             // TRESET: 컨트롤러 상태 초기화
	Region     *Protocol2Region // RTX, RTY, RTW, RTH, RTF 설정
}

type Protocol2Region struct {
	X      int
	Y      int
	Width  int
	Height int
	Full   bool // true면 RTF (전체 선택)
}

const (
	defaultP2Effect = 0
	defaultP2Color  = 2
	defaultP2Font   = 2
	defaultP2Speed  = 30
)

// BuildProtocol2Scenario: [COMON] ~ [COMOFF] 시나리오를 단일 문자열로 구성한다.
// TMODE 전환은 별도 호출(BuildProtocol2TMode)로 수행한다.
func BuildProtocol2Scenario(text string, opts Protocol2Options) []byte {
	normalized := normalizeProtocol2Options(opts)

	trimmed := trimToMaxRunes(text, MAX_TEXT_LENGTH)
	var sb strings.Builder
	sb.WriteString("[COMON]")

	if normalized.Reset {
		sb.WriteString("[TRESET]")
	}
	if normalized.Brightness > 0 {
		sb.WriteString(fmt.Sprintf("[BRIGHT%d]", normalized.Brightness))
	}
	if normalized.Repeat > 0 {
		sb.WriteString(fmt.Sprintf("[REPEAT%d]", normalized.Repeat))
	}
	if normalized.Speed > 0 {
		sb.WriteString(fmt.Sprintf("[SPEED%d]", normalized.Speed))
	}

	if normalized.Region != nil {
		r := normalized.Region
		if r.Full {
			sb.WriteString("[RTF]")
		} else {
			if r.X != 0 || r.Y != 0 {
				sb.WriteString(fmt.Sprintf("[RTX%d]", r.X))
				sb.WriteString(fmt.Sprintf("[RTY%d]", r.Y))
			}
			if r.Width != 0 || r.Height != 0 {
				sb.WriteString(fmt.Sprintf("[RTW%d]", r.Width))
				sb.WriteString(fmt.Sprintf("[RTH%d]", r.Height))
			}
		}
	}

	sb.WriteString(fmt.Sprintf("[PX%d][PY%d][CR%d][FT%d]", normalized.PX, normalized.PY, normalized.Color, normalized.Font))
	sb.WriteString(trimmed)
	sb.WriteString(fmt.Sprintf("[ACT%d]", normalized.Effect))

	if normalized.Wait > 0 {
		sb.WriteString(fmt.Sprintf("[WAIT%d]", normalized.Wait))
	}

	sb.WriteString("[COMOFF]")
	// 각 명령은 CR(0x0d)로 구분하는 것이 안전
	sb.WriteString("\r")
	return encodeProto2(sb.String())
}

func normalizeProtocol2Options(opts Protocol2Options) Protocol2Options {
	if opts.Effect < 0 {
		opts.Effect = defaultP2Effect
	}
	if opts.Color < 0 {
		opts.Color = defaultP2Color
	}
	if opts.Font <= 0 {
		opts.Font = defaultP2Font
	}
	if opts.Speed <= 0 {
		opts.Speed = defaultP2Speed
	}
	return opts
}

func trimToMaxRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// BuildProtocol2TMode returns the TMODE command with required CR (0x0d).
func BuildProtocol2TMode() []byte {
	return []byte("[TMODE]\r")
}

// BuildProtocol2Fine returns a command to end current repeat scenario.
func BuildProtocol2Fine() []byte {
	return []byte("[COMON][FINE][COMOFF]\r")
}

// encodeProto2 encodes text to EUC-KR (CP949) which many legacy LED controllers expect.
// 한글 깨짐 방지를 위해 UTF-8 대신 EUC-KR로 변환한다. 변환 실패 시 원문 바이트를 그대로 반환.
func encodeProto2(s string) []byte {
	var buf bytes.Buffer
	w := transform.NewWriter(&buf, korean.EUCKR.NewEncoder())
	if _, err := w.Write([]byte(s)); err != nil {
		return []byte(s)
	}
	_ = w.Close()
	return buf.Bytes()
}


