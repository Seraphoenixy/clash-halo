package autolaunch

import "testing"

func TestSpecCommandQuotesSpacedPathsAndMatchesExecutable(t *testing.T) {
	exe := `C:\Users\x\AppData\Local\Programs\Clash Halo\halo-host.exe`
	dir := `C:\Users\x\AppData\Local\Clash Halo`
	spec := Spec{
		Executable: exe,
		DataDir:    dir,
		ExtraArgs:  []string{"--silent-start"},
	}

	got := spec.command()
	want := `"` + exe + `" --dir "` + dir + `" --silent-start`
	if got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
	if !Matches(got, exe) {
		t.Fatalf("Matches(%q, %q) = false, want true", got, exe)
	}
	if Matches(got, `C:\Users\x\AppData\Local\Programs\Clash Halo\other.exe`) {
		t.Fatal("matches a different executable")
	}
}

func TestMatchesUnquotedExecutable(t *testing.T) {
	exe := `C:\halo\halo-host.exe`
	if !Matches(exe+` --dir C:\halo\data --silent-start`, exe) {
		t.Fatal("an unquoted executable did not match")
	}
	if Matches(exe+` --dir C:\halo\data`, `C:\other\halo-host.exe`) {
		t.Fatal("matches a different path")
	}
	if Matches("", exe) || Matches(exe, "") {
		t.Fatal("empty inputs must not match")
	}
}

func TestMatchesExecutableCaseInsensitive(t *testing.T) {
	command := `"C:\PROGRAMS\Clash Halo\HALO-HOST.EXE" --dir C:\data`
	exe := `C:\Programs\Clash Halo\halo-host.exe`
	if !Matches(command, exe) {
		t.Fatal("Windows paths are case-insensitive")
	}
}
