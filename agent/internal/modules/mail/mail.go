// Package mail implements FR-B11-1 (自建邮局): Postfix/Dovecot/OpenDKIM
// 编排——邮箱账号管理、DKIM/SPF/DMARC 配置、本机收发链路与反垃圾基础设置。
// 全部写操作先备份原配置、postfix check / doveconf -n 校验通过才应用，失败
// 自动回滚（口径同 sshmgr：回滚预案验证，防配置锁死）。外发投递依赖真实
// 服务器与域名，环境受限时如实标注，不冒充实弹。
package mail

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"taoops/agent/internal/modules/registry"
)

// Runner executes external commands; tests inject fakes.
type Runner func(bin string, args []string, stdin string) (stdout, stderr string, err error)

func runExec(bin string, args []string, stdin string) (string, string, error) {
	cmd := exec.Command(bin, args...)
	// 守护化命令（dovecot/postfix start）的子进程会继承 stdout/stderr 管道，
	// 进程退出后管道 EOF 永不到来，cmd.Run 会永久挂起；WaitDelay 在进程退出
	// 后限时收口残留管道，对正常同步命令零影响。
	cmd.WaitDelay = 5 * time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errBuf strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		// 进程本体已退出，仅管道被守护子进程持有：按退出码判定成败。
		if cmd.ProcessState.Success() {
			err = nil
		} else {
			err = fmt.Errorf("%s: exit status %d", bin, cmd.ProcessState.ExitCode())
		}
	}
	return out.String(), errBuf.String(), err
}

// Dialer opens a TCP connection for op=relay_test; tests inject fakes.
type Dialer func(host string, port int, timeout time.Duration) (net.Conn, error)

func dialTCP(host string, port int, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
}

// Account is one mailbox account (no plaintext password is ever stored).
type Account struct {
	Name      string `json:"name"`
	Domain    string `json:"domain"`
	CreatedAt string `json:"created_at"`
}

// DkimKey is one generated DKIM keypair with its DNS record text.
type DkimKey struct {
	Domain   string `json:"domain"`
	Selector string `json:"selector"`
	Dir      string `json:"dir"`
	DnsRecord string `json:"dns_record"`
	SpfRecord string `json:"spf_record"`
	DmarcRecord string `json:"dmarc_record"`
	CreatedAt string `json:"created_at"`
}

// Status is the effective mail stack snapshot.
type Status struct {
	PostfixInstalled bool   `json:"postfix_installed"`
	DovecotInstalled bool   `json:"dovecot_installed"`
	PostfixRunning   bool   `json:"postfix_running"`
	DovecotRunning   bool   `json:"dovecot_running"`
	AccountCount     int    `json:"account_count"`
	DkimDomains      int    `json:"dkim_domains"`
	Hostname         string `json:"hostname,omitempty"`
}

// Manager orchestrates the local mail stack.
type Manager struct {
	DataDir      string
	PostfixMainCF string
	DovecotConf  string
	HomeBase     string // mailbox root, default /home (injectable for tests)
	PollTimeout  time.Duration
	Run          Runner
	Dial         Dialer
	Now          func() time.Time
	mu           sync.Mutex
}

// NewManager wires a Manager over the real stack with real command execution.
func NewManager(dataDir string) *Manager {
	mainCF := os.Getenv("TAOOPS_MAIL_POSTFIX_CF")
	if mainCF == "" {
		mainCF = "/etc/postfix/main.cf"
	}
	doveCF := os.Getenv("TAOOPS_MAIL_DOVECOT_CF")
	if doveCF == "" {
		doveCF = "/etc/dovecot/dovecot.conf"
	}
	return &Manager{
		DataDir:       dataDir,
		PostfixMainCF: mainCF,
		DovecotConf:   doveCF,
		HomeBase:      "/home",
		PollTimeout:   30 * time.Second,
		Run:           runExec,
		Dial:          dialTCP,
		Now:           time.Now,
	}
}

var (
	userNameRe  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	domainRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)
	selectorRe  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	beginMarker = "# BEGIN TAOOPS-MAIL (managed by TaoOps, do not edit)"
	endMarker   = "# END TAOOPS-MAIL"
)

const (
	postfixBlock = `myhostname = %HOSTNAME%
mydomain = %DOMAIN%
myorigin = $mydomain
mydestination = $myhostname, $mydomain, localhost.$mydomain, localhost
inet_interfaces = all
inet_protocols = ipv4
home_mailbox = Maildir/
smtpd_recipient_restrictions = permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination
disable_vrfy_command = yes
smtpd_client_message_rate_limit = 100
smtpd_client_connection_count_limit = 10
`
	dovecotBlock = `protocols = imap
listen = *
mail_location = maildir:~/Maildir
mail_privileged_group = mail
first_valid_uid = 1000
`
	// dovecot 2.4 移除 mail_location，改为 mail_driver/mail_path
	//（2026-12-01 云真机实跑暴露：Ubuntu 24.04 dovecot 2.4.2 报 Unknown setting: mail_location）。
	dovecotBlock24 = `protocols = imap
listen = *
mail_driver = maildir
mail_path = ~/Maildir
mail_privileged_group = mail
first_valid_uid = 1000
`
)

func (m *Manager) accountsPath() string { return filepath.Join(m.DataDir, "mail-accounts.json") }
func (m *Manager) dkimPath() string     { return filepath.Join(m.DataDir, "mail-dkim.json") }

func (m *Manager) loadAccounts() map[string]*Account {
	accounts := map[string]*Account{}
	data, err := os.ReadFile(m.accountsPath())
	if err != nil {
		return accounts
	}
	_ = json.Unmarshal(data, &accounts)
	return accounts
}

func (m *Manager) saveAccounts(accounts map[string]*Account) error {
	if err := os.MkdirAll(m.DataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(accounts, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.accountsPath(), data, 0o600)
}

func (m *Manager) loadDkim() map[string]*DkimKey {
	keys := map[string]*DkimKey{}
	data, err := os.ReadFile(m.dkimPath())
	if err != nil {
		return keys
	}
	_ = json.Unmarshal(data, &keys)
	return keys
}

func (m *Manager) saveDkim(keys map[string]*DkimKey) error {
	if err := os.MkdirAll(m.DataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(keys, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.dkimPath(), data, 0o600)
}

func (m *Manager) runCmd(bin string, args ...string) (string, error) {
	stdout, stderr, err := m.Run(bin, args, "")
	if err != nil {
		return stdout, fmt.Errorf("%s %s: %s: %w", bin, strings.Join(args, " "), strings.TrimSpace(stderr), err)
	}
	return stdout, nil
}

// replaceBlock swaps the managed block in a config file, keeping the rest.
func replaceBlock(content, block string) string {
	lines := strings.Split(content, "\n")
	var kept []string
	inBlock := false
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, beginMarker):
			inBlock = true
		case strings.HasPrefix(line, endMarker):
			inBlock = false
		case !inBlock:
			kept = append(kept, line)
		}
	}
	out := strings.TrimRight(strings.Join(kept, "\n"), "\n")
	if out != "" {
		out += "\n"
	}
	if block != "" {
		out += beginMarker + "\n" + block + endMarker + "\n"
	}
	return out
}

// backupFile copies path to a timestamped backup; missing source is not an error.
func backupFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	backup := path + ".taoops-bak." + strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := os.MkdirAll(filepath.Dir(backup), 0o755); err != nil {
		return "", err
	}
	return backup, os.WriteFile(backup, data, 0o644)
}

// Status snapshots the mail stack state.
func (m *Manager) Status() (*Status, error) {
	st := &Status{}
	if _, err := m.runCmd("postconf", "-h", "myhostname"); err == nil {
		st.PostfixInstalled = true
	}
	if _, err := m.runCmd("doveconf", "-n"); err == nil {
		st.DovecotInstalled = true
	}
	if st.PostfixInstalled {
		if _, err := m.runCmd("postfix", "status"); err == nil {
			st.PostfixRunning = true
		}
	}
	if st.DovecotInstalled {
		if _, err := m.runCmd("doveadm", "who"); err == nil {
			st.DovecotRunning = true
		} else if out, err2 := m.runCmd("pgrep", "-x", "dovecot"); err2 == nil && strings.TrimSpace(out) != "" {
			st.DovecotRunning = true
		}
	}
	accounts := m.loadAccounts()
	st.AccountCount = len(accounts)
	st.DkimDomains = len(m.loadDkim())
	if st.PostfixInstalled {
		if out, err := m.runCmd("postconf", "-h", "myhostname"); err == nil {
			st.Hostname = strings.TrimSpace(out)
		}
	}
	return st, nil
}

// dovecotConfigBlock returns the managed dovecot block matching the installed
// dovecot generation: 2.4 renamed mail_location to mail_driver/mail_path.
// Version probe failure falls back to the legacy (2.3) block.
func (m *Manager) dovecotConfigBlock() string {
	if out, err := m.runCmd("doveconf", "--version"); err == nil {
		var maj, min int
		if _, err := fmt.Sscanf(strings.TrimSpace(out), "%d.%d", &maj, &min); err == nil && (maj > 2 || (maj == 2 && min >= 4)) {
			return dovecotBlock24
		}
	}
	return dovecotBlock
}

// Setup orchestrates Postfix/Dovecot config: backup → write managed block →
// validate (postfix check / doveconf -n) → apply (reload or start) → rollback
// on any failure.
func (m *Manager) Setup(hostname, domain string) (string, error) {
	if !domainRe.MatchString(domain) {
		return "", fmt.Errorf("mail: invalid mail domain %q", domain)
	}
	if hostname != "" && !domainRe.MatchString(hostname) {
		return "", fmt.Errorf("mail: invalid hostname %q", hostname)
	}
	if hostname == "" {
		hostname = "mail." + domain
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	mainBak, err := backupFile(m.PostfixMainCF)
	if err != nil {
		return "", fmt.Errorf("mail: backup postfix: %w", err)
	}
	doveBak, err := backupFile(m.DovecotConf)
	if err != nil {
		return "", fmt.Errorf("mail: backup dovecot: %w", err)
	}

	block := strings.ReplaceAll(postfixBlock, "%HOSTNAME%", hostname)
	block = strings.ReplaceAll(block, "%DOMAIN%", domain)
	if err := m.writeConfig(m.PostfixMainCF, block); err != nil {
		return "", err
	}
	doveBlock := m.dovecotConfigBlock()
	if err := m.writeConfig(m.DovecotConf, doveBlock); err != nil {
		return "", err
	}

	// Validate before apply; any failure rolls both files back.
	if _, err := m.runCmd("postfix", "check"); err != nil {
		m.restore(mainBak, m.PostfixMainCF, doveBak, m.DovecotConf)
		return "", fmt.Errorf("mail: postfix check failed (rolled back): %w", err)
	}
	if _, err := m.runCmd("doveconf", "-n"); err != nil {
		// dovecot 代际探测可能失误（2.3 用 mail_location，2.4 用 mail_driver/mail_path）：
		// 换另一代配置块重试一次，两代都失败才回滚（2026-12-01 云真机实跑暴露）。
		alt := dovecotBlock
		if doveBlock == dovecotBlock {
			alt = dovecotBlock24
		}
		if werr := m.writeConfig(m.DovecotConf, alt); werr == nil {
			if _, err2 := m.runCmd("doveconf", "-n"); err2 == nil {
				doveBlock = alt
			} else {
				m.restore(mainBak, m.PostfixMainCF, doveBak, m.DovecotConf)
				return "", fmt.Errorf("mail: doveconf -n failed (rolled back): %w", err2)
			}
		} else {
			m.restore(mainBak, m.PostfixMainCF, doveBak, m.DovecotConf)
			return "", fmt.Errorf("mail: doveconf -n failed (rolled back): %w", err)
		}
	}

	// Apply: reload if running, start otherwise.
	if _, err := m.runCmd("postfix", "status"); err == nil {
		if _, err := m.runCmd("postfix", "reload"); err != nil {
			m.restore(mainBak, m.PostfixMainCF, doveBak, m.DovecotConf)
			return "", fmt.Errorf("mail: postfix reload failed (rolled back): %w", err)
		}
	} else if _, err := m.runCmd("postfix", "start"); err != nil {
		m.restore(mainBak, m.PostfixMainCF, doveBak, m.DovecotConf)
		return "", fmt.Errorf("mail: postfix start failed (rolled back): %w", err)
	}
	if _, err := m.runCmd("doveadm", "reload"); err == nil {
		// running: reloaded
	} else if _, err := m.runCmd("dovecot"); err != nil {
		m.restore(mainBak, m.PostfixMainCF, doveBak, m.DovecotConf)
		return "", fmt.Errorf("mail: dovecot start failed (rolled back): %w", err)
	}
	return fmt.Sprintf("mail stack configured for %s (hostname %s), validated and applied", domain, hostname), nil
}

func (m *Manager) writeConfig(path, block string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("mail: read %s: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mail: mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(replaceBlock(string(data), block)), 0o644); err != nil {
		return fmt.Errorf("mail: write %s: %w", path, err)
	}
	return nil
}

func (m *Manager) restore(bak, path, bak2, path2 string) {
	if bak != "" {
		if data, err := os.ReadFile(bak); err == nil {
			_ = os.WriteFile(path, data, 0o644)
		}
	} else {
		_ = os.Remove(path)
	}
	if bak2 != "" {
		if data, err := os.ReadFile(bak2); err == nil {
			_ = os.WriteFile(path2, data, 0o644)
		}
	} else {
		_ = os.Remove(path2)
	}
}

// AddAccount creates a mailbox account (system user with Maildir delivery).
func (m *Manager) AddAccount(name, password, domain string) error {
	if !userNameRe.MatchString(name) {
		return fmt.Errorf("mail: invalid account name %q", name)
	}
	if !domainRe.MatchString(domain) {
		return fmt.Errorf("mail: invalid mail domain %q", domain)
	}
	if password == "" {
		return fmt.Errorf("mail: password must not be empty")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts := m.loadAccounts()
	key := name + "@" + domain
	if _, exists := accounts[key]; exists {
		return fmt.Errorf("mail: account %s already exists", key)
	}
	if _, err := m.runCmd("id", "-u", name); err == nil {
		return fmt.Errorf("mail: system user %q already exists", name)
	}
	if _, err := m.runCmd("useradd", "-m", "-s", "/usr/sbin/nologin", name); err != nil {
		return fmt.Errorf("mail: useradd: %w", err)
	}
	if _, err := m.runCmd("chpasswd", "", name+":"+password); err != nil {
		_, _ = m.runCmd("userdel", "-r", name)
		return fmt.Errorf("mail: chpasswd: %w", err)
	}
	accounts[key] = &Account{Name: name, Domain: domain, CreatedAt: m.Now().UTC().Format(time.RFC3339)}
	return m.saveAccounts(accounts)
}

// RemoveAccount deletes a mailbox account and its system user.
func (m *Manager) RemoveAccount(name, domain string) error {
	if !userNameRe.MatchString(name) {
		return fmt.Errorf("mail: invalid account name %q", name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts := m.loadAccounts()
	key := name + "@" + domain
	if _, exists := accounts[key]; !exists {
		return fmt.Errorf("mail: account %s not found", key)
	}
	if _, err := m.runCmd("id", "-u", name); err == nil {
		if _, err := m.runCmd("userdel", "-r", name); err != nil {
			return fmt.Errorf("mail: userdel: %w", err)
		}
	}
	delete(accounts, key)
	return m.saveAccounts(accounts)
}

// ListAccounts returns all mailbox accounts sorted by address.
func (m *Manager) ListAccounts() ([]*Account, error) {
	accounts := m.loadAccounts()
	keys := make([]string, 0, len(accounts))
	for k := range accounts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*Account, 0, len(keys))
	for _, k := range keys {
		out = append(out, accounts[k])
	}
	return out, nil
}

// GenDkim generates a DKIM keypair via opendkim-genkey and returns the DNS
// record texts (DKIM/SPF/DMARC). External effect needs a real server+domain.
func (m *Manager) GenDkim(domain, selector string) (*DkimKey, error) {
	if !domainRe.MatchString(domain) {
		return nil, fmt.Errorf("mail: invalid mail domain %q", domain)
	}
	if selector == "" {
		selector = "mail"
	}
	if !selectorRe.MatchString(selector) {
		return nil, fmt.Errorf("mail: invalid selector %q", selector)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := filepath.Join(m.DataDir, "dkim", domain, selector)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("mail: mkdir dkim: %w", err)
	}
	if _, err := m.runCmd("opendkim-genkey", "-b", "2048", "-d", domain, "-s", selector, "-D", dir); err != nil {
		return nil, fmt.Errorf("mail: opendkim-genkey: %w", err)
	}
	txt, err := os.ReadFile(filepath.Join(dir, selector+".txt"))
	if err != nil {
		return nil, fmt.Errorf("mail: read dkim record: %w", err)
	}
	key := &DkimKey{
		Domain:   domain,
		Selector: selector,
		Dir:      dir,
		DnsRecord: strings.TrimSpace(string(txt)),
		SpfRecord: fmt.Sprintf("%s IN TXT \"v=spf1 mx ~all\"", domain),
		DmarcRecord: fmt.Sprintf("_dmarc.%s IN TXT \"v=DMARC1; p=quarantine; rua=mailto:postmaster@%s\"", domain, domain),
		CreatedAt: m.Now().UTC().Format(time.RFC3339),
	}
	keys := m.loadDkim()
	keys[domain+"/"+selector] = key
	if err := m.saveDkim(keys); err != nil {
		return nil, err
	}
	return key, nil
}

// RelayTest sends a mail from one local account to another over real SMTP
// (127.0.0.1:25) and polls the recipient Maildir for delivery.
func (m *Manager) RelayTest(from, to, subject string) (string, error) {
	if _, _, err := splitAddr(from); err != nil {
		return "", err
	}
	toName, _, err := splitAddr(to)
	if err != nil {
		return "", err
	}
	if subject == "" {
		subject = "TaoOps relay test"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	accounts := m.loadAccounts()
	if _, ok := accounts[from]; !ok {
		return "", fmt.Errorf("mail: sender %s is not a managed account", from)
	}
	if _, ok := accounts[to]; !ok {
		return "", fmt.Errorf("mail: recipient %s is not a managed account", to)
	}
	body := "Subject: " + subject + "\r\n\r\nTaoOps relay test from " + from + " to " + to + "\r\n"
	if err := m.smtpSend(from, to, body); err != nil {
		return "", fmt.Errorf("mail: smtp send: %w", err)
	}
	// Poll the recipient Maildir for the delivered message.
	deadline := time.Now().Add(m.PollTimeout)
	for time.Now().Before(deadline) {
		path, findErr := m.findDelivered(toName, subject)
		if findErr == nil && path != "" {
			return fmt.Sprintf("delivered: %s (from %s, subject %q)", path, from, subject), nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return "", fmt.Errorf("mail: message not delivered to %s Maildir within %s", to, m.PollTimeout)
}

func (m *Manager) findDelivered(user, subject string) (string, error) {
	newDir := filepath.Join(m.HomeBase, user, "Maildir", "new")
	entries, err := os.ReadDir(newDir)
	if err != nil {
		return "", err
	}
	// Newest first: Maildir filenames sort by time prefix.
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		f, err := os.Open(filepath.Join(newDir, e.Name()))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		found := false
		for sc.Scan() {
			if strings.Contains(sc.Text(), subject) {
				found = true
				break
			}
		}
		_ = f.Close()
		if found {
			return filepath.Join(newDir, e.Name()), nil
		}
	}
	return "", fmt.Errorf("not found")
}

func (m *Manager) smtpSend(from, to, body string) error {
	conn, err := m.Dial("127.0.0.1", 25, 10*time.Second)
	if err != nil {
		return fmt.Errorf("dial 127.0.0.1:25: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	r := bufio.NewReader(conn)
	readReply := func(expect int) error {
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return fmt.Errorf("smtp read: %w", err)
			}
			if len(line) < 4 {
				return fmt.Errorf("smtp short reply: %q", line)
			}
			code, convErr := strconv.Atoi(line[:3])
			if convErr != nil {
				return fmt.Errorf("smtp bad reply: %q", line)
			}
			if line[3] == '-' {
				continue // multi-line reply
			}
			if code != expect {
				return fmt.Errorf("smtp expect %d got %d: %s", expect, code, strings.TrimSpace(line))
			}
			return nil
		}
	}
	write := func(cmd string) error {
		_, err := conn.Write([]byte(cmd + "\r\n"))
		return err
	}
	if err := readReply(220); err != nil {
		return err
	}
	steps := []struct {
		cmd    string
		expect int
	}{
		{"HELO localhost", 250},
		{"MAIL FROM:<" + from + ">", 250},
		{"RCPT TO:<" + to + ">", 250},
		{"DATA", 354},
	}
	for _, s := range steps {
		if err := write(s.cmd); err != nil {
			return err
		}
		if err := readReply(s.expect); err != nil {
			return err
		}
	}
	if err := write(body + "\r\n."); err != nil {
		return err
	}
	if err := readReply(250); err != nil {
		return err
	}
	return write("QUIT")
}

func splitAddr(addr string) (string, string, error) {
	parts := strings.SplitN(addr, "@", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("mail: invalid address %q", addr)
	}
	if !userNameRe.MatchString(parts[0]) {
		return "", "", fmt.Errorf("mail: invalid local part in %q", addr)
	}
	return parts[0], parts[1], nil
}

// Register installs the "mail.manage" handler.
func Register(r *registry.Registry, m *Manager) error {
	return r.Register("mail.manage", Handler(m))
}

// Handler returns the registry handler "mail.manage".
func Handler(m *Manager) registry.Handler {
	return func(args map[string]any) (registry.Result, error) {
		op, _ := args["op"].(string)
		switch op {
		case "status":
			st, err := m.Status()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(st)
		case "setup":
			domain, _ := args["domain"].(string)
			hostname, _ := args["hostname"].(string)
			out, err := m.Setup(hostname, domain)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: out}, nil
		case "account_add":
			name, _ := args["user"].(string)
			password, _ := args["password"].(string)
			domain, _ := args["domain"].(string)
			if err := m.AddAccount(name, password, domain); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("account %s@%s created (Maildir delivery)", name, domain)}, nil
		case "account_remove":
			name, _ := args["user"].(string)
			domain, _ := args["domain"].(string)
			if err := m.RemoveAccount(name, domain); err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: fmt.Sprintf("account %s@%s removed", name, domain)}, nil
		case "accounts_list":
			list, err := m.ListAccounts()
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(list)
		case "dkim_gen":
			domain, _ := args["domain"].(string)
			selector, _ := args["selector"].(string)
			key, err := m.GenDkim(domain, selector)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return jsonResult(key)
		case "relay_test":
			from, _ := args["from"].(string)
			to, _ := args["to"].(string)
			subject, _ := args["subject"].(string)
			out, err := m.RelayTest(from, to, subject)
			if err != nil {
				return registry.Result{ExitCode: 1}, err
			}
			return registry.Result{ExitCode: 0, Output: out}, nil
		default:
			return registry.Result{ExitCode: 1}, fmt.Errorf("mail: unknown op %q", op)
		}
	}
}

func jsonResult(v any) (registry.Result, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return registry.Result{ExitCode: 1}, err
	}
	return registry.Result{ExitCode: 0, Output: string(data)}, nil
}
