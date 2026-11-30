package modules

import (
	"path/filepath"
	"testing"

	"taoops/agent/internal/modules/registry"
)

func TestRegisterAllInstallsEveryModule(t *testing.T) {
	dir := t.TempDir()
	p := Paths{
		ConfDir:    filepath.Join(dir, "conf"),
		BackupDir:  filepath.Join(dir, "backup"),
		SessionDir: filepath.Join(dir, "sessions"),
		LogDir:     filepath.Join(dir, "logs"),
		PackageDir: filepath.Join(dir, "pkg"),
		InstallDir: filepath.Join(dir, "opt"),
		AuditPath:  filepath.Join(dir, "audit.log"),
		DataDir:    filepath.Join(dir, "data"),
	}
	r := registry.New()
	if _, err := RegisterAll(r, p); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	want := []string{
		"app.deploy",
		"apps.manage",
		"apps.tasks",
		"apps.toolbox",
		"backup.manage",
		"cron.manage",
		"db.manage",
		"docker.manage",
		"env.manage",
		"files.batch",
		"files.manage",
		"files.search",
		"files.share",
		"files.trash",
		"ftp.manage",
		"fw.manage",
		"geoip.manage",
		"lb.manage",
		"logclean.manage",
		"mail.manage",
		"migrate.manage",
		"runtime.guard",
		"runtime.projects",
		"s3mount.manage",
		"sec.manage",
		"sftp.manage",
		"site.manage",
		"site.proxy",
		"sshmgr.manage",
		"ssl.manage",
		"sysinfo.overview",
		"tamper.guard",
		"term.manage",
		"webserver.manage",
		"webstats.manage",
	}
	got := r.Names()
	if len(got) != len(want) {
		t.Fatalf("registered = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("registered = %v, want %v", got, want)
		}
	}
}

func TestRegisterAllTwiceIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	p := Paths{AuditPath: filepath.Join(dir, "a.log")}
	r := registry.New()
	if _, err := RegisterAll(r, p); err != nil {
		t.Fatalf("first RegisterAll: %v", err)
	}
	if _, err := RegisterAll(r, p); err != nil {
		t.Fatalf("second RegisterAll: %v", err)
	}
	if len(r.Names()) != 35 {
		t.Fatalf("names = %v", r.Names())
	}
}
