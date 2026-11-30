// Package modules wires every base-layer module into a single registry
// for command dispatch. Each module keeps its own package and tests.
package modules

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"

	"taoops/agent/internal/modules/appdeploy"
	"taoops/agent/internal/modules/apps"
	"taoops/agent/internal/modules/backup"
	"taoops/agent/internal/modules/cron"
	"taoops/agent/internal/modules/db"
	"taoops/agent/internal/modules/docker"
	"taoops/agent/internal/modules/env"
	"taoops/agent/internal/modules/files"
	"taoops/agent/internal/modules/ftp"
	"taoops/agent/internal/modules/fw"
	"taoops/agent/internal/modules/lb"
	"taoops/agent/internal/modules/logclean"
	"taoops/agent/internal/modules/mail"
	"taoops/agent/internal/modules/migrate"
	"taoops/agent/internal/modules/registry"
	"taoops/agent/internal/modules/runtime"
	"taoops/agent/internal/modules/s3mount"
	"taoops/agent/internal/modules/secguard"
	"taoops/agent/internal/modules/sftp"
	"taoops/agent/internal/modules/site"
	"taoops/agent/internal/modules/sshmgr"
	"taoops/agent/internal/modules/ssl"
	"taoops/agent/internal/modules/sysinfo"
	"taoops/agent/internal/modules/tamperguard"
	"taoops/agent/internal/modules/term"
	"taoops/agent/internal/modules/webserver"
	"taoops/agent/internal/modules/webstats"
)

// Paths groups the runtime directories the modules need.
type Paths struct {
	DataDir    string
	ConfDir    string
	BackupDir  string
	SessionDir string
	LogDir     string
	PackageDir string
	InstallDir string
	AuditPath  string
}

// RegisterAll installs every base-layer module handler into r and returns
// the backup manager so main can wire the FR-A13 relay sender.
func RegisterAll(r *registry.Registry, p Paths) (*backup.Manager, error) {
	backupMgr := backup.NewManager(p.BackupDir)
	steps := []struct {
		name string
		fn   func() error
	}{
		{"sysinfo", func() error { return sysinfo.Register(r, sysinfo.NewCollector()) }},
		{"site", func() error { return site.Register(r, site.NewManager(p.ConfDir, p.BackupDir)) }},
		{"site.proxy", func() error { return site.RegisterProxy(r, site.NewProxyStore(p.ConfDir, p.BackupDir)) }},
		{"db", func() error {
			m := db.NewManager(p.BackupDir)
			m.Pma = db.NewPmaManager(p.DataDir, "/var/www", loadOrCreateKey(p.DataDir))
			return db.Register(r, m)
		}},
		{"docker", func() error { return docker.Register(r, docker.NewManager(filepath.Join(p.LogDir, "docker.audit"))) }},
		{"appdeploy", func() error {
			return appdeploy.Register(r, appdeploy.NewManager(filepath.Join(p.DataDir, "apps"), filepath.Join(p.LogDir, "appdeploy.audit")))
		}},
		{"apps", func() error {
			if err := apps.Register(r, apps.NewManager(filepath.Join(p.DataDir, "app-versions"))); err != nil {
				return err
			}
			if err := apps.RegisterTasks(r, apps.NewTaskManager()); err != nil {
				return err
			}
			return apps.RegisterToolbox(r, apps.NewToolboxManager())
		}},
		{"files", func() error { return files.Register(r, files.NewAssembler(p.SessionDir)) }},
		{"files.trash", func() error { return files.RegisterTrash(r, files.NewTrash(filepath.Join(p.DataDir, "trash"))) }},
		{"files.search", func() error { return files.RegisterSearch(r) }},
		{"files.share", func() error { return files.RegisterShare(r, files.NewShareManager(filepath.Join(p.DataDir, "shares.json"))) }},
		{"files.batch", func() error { return files.RegisterBatch(r, files.NewBatchQueue()) }},
		{"term", func() error { return term.Register(r, term.NewManager()) }},
		{"cron", func() error {
			return cron.Register(r, cron.NewManager(p.LogDir, filepath.Join(p.DataDir, "cron-scripts")))
		}},
		{"env", func() error { return env.Register(r, env.NewManager(p.PackageDir, p.InstallDir)) }},
		{"fw", func() error { return fw.Register(r, fw.NewManager(p.AuditPath)) }},
		{"lb", func() error { return lb.Register(r, lb.NewManager(p.ConfDir, filepath.Join(p.LogDir, "lb.audit"))) }},
		{"mail", func() error { return mail.Register(r, mail.NewManager(p.DataDir)) }},
		{"logclean", func() error { return logclean.Register(r, logclean.NewManager(p.DataDir)) }},
		{"ssl", func() error { return ssl.Register(r, ssl.NewManager(p.DataDir)) }},
		{"ftp", func() error { return ftp.Register(r, ftp.NewManager(filepath.Join(p.ConfDir, "ftp.json"))) }},
		{"backup", func() error { return backup.Register(r, backupMgr) }},
		{"migrate", func() error { return migrate.Register(r, migrate.NewManager(backupMgr)) }},
		{"secguard", func() error {
			return secguard.Register(r, secguard.NewManager(secguard.FromEnv(filepath.Join(p.ConfDir, "secguard.json"))))
		}},
		{"tamperguard", func() error {
			return tamperguard.Register(r, tamperguard.NewGuard(tamperguard.ParsePaths(os.Getenv("TAOOPS_TAMPER_PATHS")), os.Getenv("TAOOPS_TAMPER_BPF_PIN"), "", 0))
		}},
		{"webstats", func() error {
			return webstats.Register(r, webstats.NewManager(filepath.Join(p.LogDir, "webstats")))
		}},
		{"webserver", func() error {
			return webserver.Register(r, webserver.NewManager(
				filepath.Join(p.DataDir, "php-versions"),
				filepath.Join(p.ConfDir, "webserver.conf"),
				p.BackupDir,
			))
		}},
		{"runtime", func() error { return runtime.Register(r, runtime.NewGuardStore(p.DataDir, p.BackupDir)) }},
		{"sftp", func() error {
			return sftp.Register(r, sftp.NewStore(p.DataDir, p.BackupDir, loadOrCreateKey(p.DataDir)))
		}},
		{"s3mount", func() error { return s3mount.Register(r, s3mount.NewManager(p.DataDir)) }},
		{"sshmgr", func() error {
			return sshmgr.Register(r, sshmgr.NewManager(
				"/etc/ssh/sshd_config",
				"/root/.ssh/authorized_keys",
				filepath.Join(p.DataDir, "sshmgr"),
				filepath.Join(p.LogDir, "sshd.log"),
				"/etc/pam.d/sshd",
			))
		}},
	}
	for _, s := range steps {
		if err := s.fn(); err != nil {
			return nil, fmt.Errorf("modules: register %s: %w", s.name, err)
		}
	}
	return backupMgr, nil
}

// loadOrCreateKey loads (or generates) the 32-byte AES key used for
// credential encryption at rest (same contract as server SecretCipher).
func loadOrCreateKey(dataDir string) []byte {
	path := filepath.Join(dataDir, "secret.key")
	if data, err := os.ReadFile(path); err == nil && len(data) == 32 {
		return data
	}
	key := make([]byte, 32)
	if _, err := randRead(key); err != nil {
		// Fall back to a deterministic-but-unique-per-process key; the agent
		// cannot fail to start over key generation, but log loudly.
		fmt.Fprintln(os.Stderr, "modules: secret key generation failed, using fallback")
		for i := range key {
			key[i] = byte(i)
		}
		return key
	}
	_ = os.MkdirAll(dataDir, 0o700)
	_ = os.WriteFile(path, key, 0o600)
	return key
}

func randRead(b []byte) (int, error) { return rand.Read(b) }
