# covparse.py — dotnet 分支门禁口径测量工具（类级条件数）
# 用法: python3 scripts/covparse.py <cobertura.xml> [目标类名...]
# 口径: coverlet XPlat Code Coverage(cobertura)，coverage.runsettings 排除 Grpc/Regex 生成代码;
#       逐行汇总 condition-coverage(a/b) 为类级条件数，豁免清单条件不计入门禁分母（见 docs/对账表-豁免清单.md）。
# 出包硬闸「可达分支 100%」以本工具输出为准；历史版本曾仅存沙箱 .tmp 致 2026-12-07 无法复现，现按源码持久化铁律入库。
import sys, xml.etree.ElementTree as ET
tree = ET.parse(sys.argv[1]); root = tree.getroot()
rows = []
for cls in root.iter('class'):
    name = cls.get('name'); fn = cls.get('filename')
    for line in cls.iter('line'):
        if line.get('branch') == 'True':
            cd = line.get('condition-coverage')
            if cd and '(' in cd:
                parts = cd[cd.index('(')+1:cd.index(')')].split('/')
                covered, total = int(parts[0]), int(parts[1])
                if covered < total:
                    rows.append((fn, name.split('.')[-1], line.get('number'), f"{covered}/{total}"))
        else:
            if int(line.get('hits')) == 0:
                rows.append((fn, name.split('.')[-1], line.get('number'), 'miss'))
tot_c = tot_t = 0
for cls in root.iter('class'):
    for line in cls.iter('line'):
        if line.get('branch') == 'True' and line.get('condition-coverage') and '(' in line.get('condition-coverage'):
            cd = line.get('condition-coverage')
            parts = cd[cd.index('(')+1:cd.index(')')].split('/')
            tot_c += int(parts[0]); tot_t += int(parts[1])
print(f"TOTAL condition {tot_c}/{tot_t} = {tot_c/tot_t*100:.1f}%")
print("--- uncovered (target classes) ---")
targets = sys.argv[2:] if len(sys.argv) > 2 else None
for fn, cls, ln, st in rows:
    if targets is None or any(t in cls for t in targets):
        print(f"{fn} {cls} line {ln} [{st}]")
