package console

import "fmt"

// Dark+ colors from X_mail. The ordinary text and canvas use the terminal defaults.
const (
	Mint  = "114"
	Sky   = "117"
	Iris  = "147"
	Amber = "221"
	Coral = "203"
	Steel = "245"
	Soft  = "250"
	Azure = "81"
	Sand  = "187"
)

var palette = map[string]uint32{
	Mint: 0x4EC9B0, Sky: 0x9CDCFE, Iris: 0xC6A0FF, Amber: 0xFFD580,
	Coral: 0xF48771, Steel: 0x808A96, Soft: 0xB4BCC5, Azure: 0x569CD6, Sand: 0xDCDCAA,
}

func Ink(code string) string {
	if rgb, ok := palette[code]; ok {
		return fmt.Sprintf("#%06X", rgb)
	}
	return code
}
func (s Streams) Paint(code, msg string) string {
	if !s.Color || msg == "" {
		return msg
	}
	if rgb, ok := palette[code]; ok && s.TrueColor {
		return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", rgb>>16, rgb>>8&255, rgb&255, msg)
	}
	return "\x1b[38;5;" + code + "m" + msg + "\x1b[0m"
}
func (s Streams) Strong(code, msg string) string {
	if !s.Color || msg == "" {
		return msg
	}
	return "\x1b[1m" + s.Paint(code, msg)
}
