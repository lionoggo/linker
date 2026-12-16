package helper

import (
	"strings"
	"testing"
)

func rejectedWindowsPaths() []string {
	return []string{
		"", `C:`, `C:\`, `C:relative`, `\rooted`, `relative\input.pem`,
		`\\server\share\input.pem`, `//server/share/input.pem`, `\\?\C:\input.pem`, `\\.\C:\input.pem`,
		`\\?\UNC\server\share\input.pem`, `\??\C:\input.pem`, `\Device\HarddiskVolume1\input.pem`,
		`\\?\GLOBALROOT\Device\HarddiskVolume1\input.pem`,
		`C:\GLOBALROOT\input.pem`, `C:\Users\Owner\file.pem:secret`, `C:\Users\Owner:stream\file.pem`,
		`C:\Users\Owner\..\secret`, `C:\Users\Owner\.\input`, `C:\Users\Owner\\input`,
		`C:/Users/Owner/input`, `C:\Users/Owner\input`, `C:\Users\Owner\trailing.`, `C:\Users\Owner\trailing `,
		`C:\Users\Owner\ leading`, `C:\Users\Owner\CON`, `C:\Users\Owner\con.pem`,
		`C:\Users\Owner\NUL .pem`, `C:\Users\Owner\aux\input`, `C:\Users\Owner\PRN`,
		`C:\Users\Owner\COM1.txt`, `C:\Users\Owner\lpt9`, `C:\Users\Owner\COM¹.txt`,
		`C:\Users\Owner\LPT².txt`, `C:\Users\Owner\CONIN$`, `C:\Users\Owner\CONOUT$`,
		`C:\Users\Owner\*.pem`, `C:\Users\Owner\file?.pem`,
		`C:\Users\Owner\file|pipe`, `C:\Users\Owner\file"quote`,
		"C:\\Users\\Owner\\bad\x00name", "C:\\Users\\Owner\\bad\nname", "C:\\Users\\Owner\\bad\x7fname",
		"C:\\Users\\Owner\\bad" + string([]byte{255}), `C:\Users\Owner\` + strings.Repeat("x", 32761),
	}
}

func TestWindowsPathSyntaxRejectsUnsafeSpellings(t *testing.T) {
	for i, path := range rejectedWindowsPaths() {
		if err := validateWindowsPathSyntax(path); err == nil {
			t.Errorf("unsafe spelling %d accepted", i)
		}
	}
}
func TestWindowsPathSyntaxAllowsLocalSpellings(t *testing.T) {
	for _, path := range []string{`C:\Users\Owner\input.pem`, `c:\users\owner\证书.pem`, `D:\Owner\some file.json`, `C:\Users\RUNNER~1\input.pem`, `C:\Users\Owner\com10.txt`, `C:\Users\Owner\normal..file`, `C:\Users\Owner\$HOME.pem`, `C:\Users\Owner\%APPDATA%\input`, `C:\Users\Owner\{tag}.pem`, `C:\Users\Owner\~\input`} {
		if err := validateWindowsPathSyntax(path); err != nil {
			t.Errorf("local spelling rejected: %v", err)
		}
	}
}
