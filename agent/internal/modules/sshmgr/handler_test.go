package sshmgr

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

// Handler 分发层：逐个 op 走一遍命令路由与错误路径（单测用假 Runner）。
func TestHandler_DispatchArms(t *testing.T) {
	m, _ := testManager(t)
	h := Handler(m)

	// get_config：结构化 JSON 回 Output
	res, err := h(map[string]any{"op": "get_config"})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, `"ports"`) {
		t.Fatalf("get_config: %+v, %v", res, err)
	}

	// set_port：合法与非法端口
	if res, err = h(map[string]any{"op": "set_port", "port": float64(19330)}); err != nil || res.ExitCode != 0 {
		t.Fatalf("set_port: %+v, %v", res, err)
	}
	if res, err = h(map[string]any{"op": "set_port", "port": "not-a-number"}); err == nil || res.ExitCode != 1 {
		t.Fatalf("set_port invalid: %+v, %v", res, err)
	}

	// rollback / backups
	if res, err = h(map[string]any{"op": "rollback"}); err != nil || res.ExitCode != 0 {
		t.Fatalf("rollback: %+v, %v", res, err)
	}
	if res, err = h(map[string]any{"op": "backups"}); err != nil || !strings.Contains(res.Output, "backups") {
		t.Fatalf("backups: %+v, %v", res, err)
	}

	// keys 三连（base64 体用合法编码：32 字节 → 44 字符含填充）
	body := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xC3}, 32))
	pub := "ssh-ed25519 " + body + " test@host"
	if res, err = h(map[string]any{"op": "keys_add", "key": pub}); err != nil || res.ExitCode != 0 {
		t.Fatalf("keys_add: %+v, %v", res, err)
	}
	if res, err = h(map[string]any{"op": "keys_list"}); err != nil || !strings.Contains(res.Output, "keys") {
		t.Fatalf("keys_list: %+v, %v", res, err)
	}
	if res, err = h(map[string]any{"op": "keys_remove", "fingerprint": "SHA256:nope"}); err == nil || res.ExitCode != 1 {
		t.Fatalf("keys_remove missing: %+v, %v", res, err)
	}

	// logins：limit 参数与缺省（日志文件不存在 → 可读错误）
	if res, err = h(map[string]any{"op": "logins", "limit": float64(5)}); err == nil || res.ExitCode != 1 {
		t.Fatalf("logins missing log: %+v, %v", res, err)
	}

	// totp 状态/启停：模块缺失路径
	if res, err = h(map[string]any{"op": "totp_status"}); err != nil || !strings.Contains(res.Output, "module_present") {
		t.Fatalf("totp_status: %+v, %v", res, err)
	}
	if res, err = h(map[string]any{"op": "totp_enable"}); err == nil || res.ExitCode != 1 {
		t.Fatalf("totp_enable without module: %+v, %v", res, err)
	}
	if res, err = h(map[string]any{"op": "totp_disable"}); err == nil || res.ExitCode != 1 {
		t.Fatalf("totp_disable unwired: %+v, %v", res, err)
	}

	// 未知 op：ExitCode 2
	if res, err = h(map[string]any{"op": "reboot_node"}); err == nil || res.ExitCode != 2 {
		t.Fatalf("unknown op: %+v, %v", res, err)
	}
}

// toInt 各形态：float64 / int / string / 其他。
func TestToInt_Forms(t *testing.T) {
	if v, ok := toInt(float64(42)); !ok || v != 42 {
		t.Fatalf("float64: %v %v", v, ok)
	}
	if v, ok := toInt(7); !ok || v != 7 {
		t.Fatalf("int: %v %v", v, ok)
	}
	if v, ok := toInt("19330"); !ok || v != 19330 {
		t.Fatalf("string: %v %v", v, ok)
	}
	if _, ok := toInt(nil); ok {
		t.Fatal("nil must not parse")
	}
}
