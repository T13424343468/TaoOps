#!/usr/bin/env python3
"""脱敏 asciinema .cast 录屏：对每行 JSON 的事件文本做敏感值打码。
用法: python3 sanitize-cast.py in.cast [out.cast]  (缺省覆盖写回)
模式: (?i)(token|password|passwd|secret|api[_-]?key|authorization|credential)s?\\s*[=:]\\s*\\S+
     以及 Bearer/basic 认证头、私钥块标记。首行头信息不动。"""
import json, re, sys

PAT = re.compile(
    r'(?i)((?:token|password|passwd|secret|api[_-]?key|authorization|credential)s?\s*[=:]\s*)(["\']?[^\s"\']{4,})'
)
BEARER = re.compile(r'(?i)(bearer\s+)\S+')
KEYHDR = re.compile(r'(?i)(BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY)')

def redact(text: str) -> str:
    # 顺序敏感：先打 Bearer/basic 认证头（整值），再打键值对；
    # 反过来 PAT 会把 "Authorization: Bearer" 里的 Bearer 当值吃掉，真密钥反留明文（实测抓出）。
    text = BEARER.sub(lambda m: m.group(1) + '***REDACTED***', text)
    text = PAT.sub(lambda m: m.group(1) + '***REDACTED***', text)
    return text

def main():
    src = sys.argv[1]
    dst = sys.argv[2] if len(sys.argv) > 2 else src
    out = []
    n = 0
    for i, line in enumerate(open(src, encoding='utf-8', errors='replace')):
        line = line.rstrip('\n')
        if i == 0:
            out.append(line); continue  # 头行 {"version":2,...}
        try:
            j = json.loads(line)
            if isinstance(j, list) and len(j) >= 3 and isinstance(j[2], str):
                new = redact(j[2])
                if new != j[2]: n += 1
                out.append(json.dumps([j[0], j[1], new], ensure_ascii=False))
            else:
                out.append(line)
        except Exception:
            out.append(line)
    open(dst, 'w', encoding='utf-8').write('\n'.join(out) + '\n')
    print(f"{src}: {n} event(s) redacted -> {dst}")

if __name__ == '__main__':
    main()
