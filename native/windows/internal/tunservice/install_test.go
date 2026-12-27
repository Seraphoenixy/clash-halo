package tunservice

import (
	"os"
	"path/filepath"

	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

func TestPrepareFilesStagesBothExecutables(t *testing.T) {
	root := t.TempDir()
	appDir := filepath.Join(root, "app")
	protected := filepath.Join(root, "protected")
	dataDir := filepath.Join(root, "data")
	for _, dir := range []string{appDir, dataDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	coreBody := []byte("fake Mihomo binary for the installer test")
	if err := os.WriteFile(filepath.Join(appDir, "mihomo.exe"), coreBody, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := prepareFiles(InstallOptions{
		AppDir:       appDir,
		DataDir:      dataDir,
		ProtectedDir: protected,
		skipACLCheck: true,
	}, t.Logf)
	if err != nil {
		t.Fatalf("prepareFiles: %v", err)
	}
	if cfg.ProtectedDir != protected {
		t.Fatalf("protected = %q", cfg.ProtectedDir)
	}
	if got, err := os.ReadFile(cfg.CorePath); err != nil || string(got) != string(coreBody) {
		t.Fatalf("approved core = %q, %v", got, err)
	}
	hash, err := ComputeSHA256File(cfg.CorePath)
	if err != nil || hash != cfg.CoreSHA256 {
		t.Fatalf("hash = %s, want %s (%v)", hash, cfg.CoreSHA256, err)
	}
	// The service binary is the running executable, copied into the protected
	// directory so SCM never runs a file the user can replace.
	servicePath := filepath.Join(protected, ServiceExeName)
	self, _ := os.Executable()
	selfInfo, err := os.Stat(self)
	if err != nil {
		t.Fatal(err)
	}
	serviceInfo, err := os.Stat(servicePath)
	if err != nil {
		t.Fatalf("service copy missing: %v", err)
	}
	if serviceInfo.Size() != selfInfo.Size() {
		t.Fatalf("service copy is %d bytes, executable is %d", serviceInfo.Size(), selfInfo.Size())
	}
	if _, err := LoadConfig(filepath.Join(protected, ConfigFileName)); err != nil {
		t.Fatalf("saved config unreadable: %v", err)
	}
}

func TestPrepareFilesRejectsMissingCore(t *testing.T) {
	root := t.TempDir()
	_, err := prepareFiles(InstallOptions{
		AppDir:       filepath.Join(root, "app"),
		DataDir:      filepath.Join(root, "data"),
		ProtectedDir: filepath.Join(root, "protected"),
		skipACLCheck: true,
	}, t.Logf)
	if err == nil {
		t.Fatal("a missing core must fail the install")
	}
}

// Install and Uninstall must refuse to touch the SCM without elevation. The
// elevated path is covered by the admin-only verification checklist.
func TestInstallRequiresElevation(t *testing.T) {
	if isElevated() {
		t.Skip("this test only checks the unelevated refusal")
	}
	if _, err := Install(InstallOptions{}, nil); err == nil {
		t.Fatal("unelevated Install must fail")
	}
	if err := Uninstall(nil); err == nil {
		t.Fatal("unelevated Uninstall must fail")
	}
}

// mgr.CreateService substitutes SERVICE_WIN32_OWN_PROCESS for a zero
// ServiceType, but mgr.UpdateConfig does not: it passes the zero to
// ChangeServiceConfig, which fails with "The parameter is incorrect." A fresh
// install therefore worked while every upgrade failed, and an app update is
// exactly an upgrade. The registration must carry the type explicitly.
func TestServiceConfigNamesTheServiceType(t *testing.T) {
	cfg := serviceConfig()
	if cfg.ServiceType != windows.SERVICE_WIN32_OWN_PROCESS {
		t.Fatalf("ServiceType = %d, want SERVICE_WIN32_OWN_PROCESS", cfg.ServiceType)
	}
	if cfg.StartType != mgr.StartAutomatic {
		t.Fatalf("StartType = %d, want automatic", cfg.StartType)
	}
	if cfg.ServiceStartName != "LocalSystem" {
		t.Fatalf("ServiceStartName = %q", cfg.ServiceStartName)
	}
	// Both registration paths must share one description, or an upgrade would
	// quietly drop the display name the first install set.
	if cfg.DisplayName == "" || cfg.Description == "" {
		t.Fatalf("display name or description empty: %+v", cfg)
	}
}
