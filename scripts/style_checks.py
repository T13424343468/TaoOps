#!/usr/bin/env python3
"""TaoOps 前端样式检查（总线制度 tao-design-standard v3.1 六.1：可复跑样式检查脚本）。

检查项：
1. 内联 hex 扫描（二.2）：pages/ 下 style 内联色值，豁免名单=终端语义色（tokens.ts 登记）。
2. 对比度矩阵（二.3）：正文与主按钮白字 on 强调色 ≥3.0（浅深两主题逐对验）。
3. 间距网格（三.2）：style 内联 margin/padding 数值须为 4 的倍数。
4. 空态存在性（六.2）：含 Table 的页面须有 loading 或 Empty/空文案处理。

用法：python3 scripts/style_checks.py  （exit 0 = 全绿）
"""
import json
import re
import sys
from pathlib import Path

SRC = Path(__file__).resolve().parent.parent / "web" / "src"
PAGES = SRC / "pages"

# 二.2 豁免名单：终端语义色（tokens.ts TERMINAL_EXEMPT 登记，随终端语义不随主题）
TERMINAL_EXEMPT = {"#000", "#0f0", "#111", "#222", "#ddd", "#6f9"}
# CSS 变量与 var() 引用不算内联 hex
VAR_REF = re.compile(r"var\(--taoops-[a-z-]+")
HEX_INLINE = re.compile(r"(?<!var\()#[0-9a-fA-F]{3,8}\b")
SPACING = re.compile(r"\b(margin|padding)(?:[A-Za-z]*?)\s*:\s*(\d+)(?:px)?\b")

def rel_contrast(hex1: str, hex2: str) -> float:
    """WCAG 相对亮度对比度。"""
    def lum(h: str) -> float:
        h = h.lstrip("#")
        if len(h) == 3:
            h = "".join(c * 2 for c in h)
        r, g, b = (int(h[i:i+2], 16) / 255 for i in (0, 2, 4))
        def lin(c: float) -> float:
            return c / 12.92 if c <= 0.04045 else ((c + 0.055) / 1.055) ** 2.4
        return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
    l1, l2 = lum(hex1), lum(hex2)
    hi, lo = max(l1, l2), min(l1, l2)
    return (hi + 0.05) / (lo + 0.05)

def check_inline_hex() -> list[str]:
    fails = []
    for f in sorted(PAGES.glob("*.tsx")):
        text = f.read_text(encoding="utf-8")
        for m in HEX_INLINE.finditer(text):
            val = m.group(0).lower()
            if val in TERMINAL_EXEMPT:
                continue
            # var() 内的 fallback 值（var(--x, #fff)）允许：主题切换由变量承担
            start = m.start()
            before = text[max(0, start-40):start]
            if VAR_REF.search(before) and before.rstrip().endswith(","):
                continue
            line = text.count("\n", 0, start) + 1
            fails.append(f"{f.name}:{line} 内联色值 {val}（二.2 禁内联 hex，改走语义令牌 var()）")
    return fails

def check_contrast() -> list[str]:
    fails = []
    sys.path.insert(0, str(SRC.parent / "src" / "styles"))
    tokens_mod = None
    try:
        import importlib.util
        spec = importlib.util.spec_from_file_location(
            "tokens", SRC / "styles" / "tokens.ts")
        # tokens.ts 是 TS 文件，直接解析常量（简单正则提取，避免引 TS 编译器）
        text = (SRC / "styles" / "tokens.ts").read_text(encoding="utf-8")
        def grab(name: str) -> dict:
            m = re.search(rf"export const {name}[^=]*=\s*{{(.*?)}}", text, re.S)
            out = {}
            for k, v in re.findall(r"(\w+):\s*\"(#[0-9a-fA-F]{6})\"", m.group(1)):
                out[k] = v
            return out
        light = grab("LIGHT_TOKENS")
        dark = grab("DARK_TOKENS")
        for theme_name, t in (("浅色", light), ("深色", dark)):
            # 正文 on 卡片
            c = rel_contrast(t["ink"], t["card"])
            if c < 3.0:
                fails.append(f"{theme_name}主题 正文/卡片 对比度 {c:.2f} < 3.0（二.3）")
            # 主按钮白字 on 强调色
            c = rel_contrast("#FFFFFF", t["accent"])
            if c < 3.0:
                fails.append(f"{theme_name}主题 主按钮白字/强调色 对比度 {c:.2f} < 3.0（二.3）")
            # 次级文字 on 卡片
            c = rel_contrast(t["ink2"], t["card"])
            if c < 3.0:
                fails.append(f"{theme_name}主题 次级文字/卡片 对比度 {c:.2f} < 3.0（二.3）")
    except Exception as e:  # noqa: BLE001
        fails.append(f"令牌解析失败：{e}")
    return fails

def check_spacing_grid() -> list[str]:
    fails = []
    for f in sorted(PAGES.glob("*.tsx")):
        text = f.read_text(encoding="utf-8")
        for m in SPACING.finditer(text):
            val = int(m.group(2))
            if val % 4 != 0:
                line = text.count("\n", 0, m.start()) + 1
                fails.append(f"{f.name}:{line} 间距 {m.group(1)}:{val} 不在 4/8 网格（三.2）")
    return fails

def check_empty_states() -> list[str]:
    fails = []
    for f in sorted(PAGES.glob("*.tsx")):
        text = f.read_text(encoding="utf-8")
        if "<Table" not in text:
            continue
        has_loading = "loading={" in text
        has_empty = ("Empty" in text or "emptyText" in text
                     or "locale={{" in text or "暂无" in text or "未检测到" in text
                     or "没有" in text or "无记录" in text)
        if not (has_loading or has_empty):
            fails.append(f"{f.name} 含 Table 但未见 loading/空态处理（六.2 空态必设计）")
    return fails

def main() -> int:
    all_fails: list[list[str]] = []
    hex_fails = check_inline_hex()
    contrast_fails = check_contrast()
    spacing_fails = check_spacing_grid()
    empty_fails = check_empty_states()
    all_fails = [hex_fails, contrast_fails, spacing_fails, empty_fails]
    names = ["内联hex", "对比度", "间距网格", "空态"]
    total = sum(len(x) for x in all_fails)
    for name, fails in zip(names, all_fails):
        status = "绿" if not fails else f"红×{len(fails)}"
        print(f"[{status}] {name}")
        for f in fails[:20]:
            print(f"  - {f}")
        if len(fails) > 20:
            print(f"  ... 共 {len(fails)} 条")
    print(f"\n总计：{'全绿' if total == 0 else f'{total} 处违规'}")
    return 0 if total == 0 else 1

if __name__ == "__main__":
    sys.exit(main())
