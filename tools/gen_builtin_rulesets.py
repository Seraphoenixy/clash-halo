"""Generate the built-in rule-set catalogue from Clash Verge Rev's live profile.

Reads `clash-verge.yaml` from %APPDATA%, converts each `rule-providers` entry to
the Halo `inline` rule_set shape, adds the curated `geosite-cn` suffixes from
`data/cn_services.txt`, and writes one JSON file with the payloads plus a small
metadata table (tag, Chinese label, entry count, category).

Dev-time tool, run from the repo root:

    python tools/gen_builtin_rulesets.py
"""

import io
import json
import os
import re
import sys

SRC = os.path.join(
    os.environ['APPDATA'],
    'io.github.clash-verge-rev.clash-verge-rev',
    'clash-verge.yaml',
)
OUT = 'src-tauri/src/rules.json'
# Supplemental set that the reference client does not ship. It is generated
# together with the rest so the Rust side stays a single immutable catalogue.
CN_SERVICES = os.path.join(
    os.path.dirname(os.path.abspath(__file__)), 'data', 'cn_services.txt'
)

# 未配置中文名称的规则集使用原标签。
LABELS = {
    'geosite-cn': '中国大陆服务',
    'geosite-youtube': 'YouTube',
    'geosite-bilibili': '哔哩哔哩',
    'geosite-netflix': 'Netflix',
    'geosite-disney': 'Disney+',
    'geosite-category-ai': 'AI 服务',
    'geosite-github': 'GitHub',
    'geosite-telegram': 'Telegram',
    'geosite-google': 'Google',
    'geosite-apple': 'Apple',
    'geosite-microsoft': '微软',
    'geosite-tiktok': 'TikTok',
    'geosite-category-games': '游戏平台',
    'geosite-private': '私有域名',
    'geosite-geolocation': '地理定位/广告',
    'geoip-private': '私有地址段',
    'geoip-cn': '中国大陆 IP',
    'geoip-netflix': 'Netflix IP',
    'geoip-telegram': 'Telegram IP',
}

# Rust 按此顺序生成默认分流规则。geosite-cn 优先匹配国内服务，
# 其余域名规则排在 IP 规则之前，Mihomo 匹配 IP 规则时按需解析域名。
ORDER = [
    'geosite-cn',
    'geosite-youtube',
    'geosite-bilibili',
    'geosite-netflix',
    'geosite-disney',
    'geosite-category-ai',
    'geosite-github',
    'geosite-telegram',
    'geosite-google',
    'geosite-apple',
    'geosite-microsoft',
    'geosite-tiktok',
    'geosite-category-games',
    'geosite-private',
    'geosite-geolocation',
    'geoip-private',
    'geoip-netflix',
    'geoip-telegram',
    'geoip-cn',
]


def parse_providers():
    lines = io.open(SRC, encoding='utf-8').read().split('\n')
    start = next(i for i, l in enumerate(lines) if l.startswith('rule-providers:'))
    end = next(i for i, l in enumerate(lines) if l.startswith('rules:'))
    prov = {}
    cur = None
    for line in lines[start + 1:end]:
        m = re.match(r'^  ([\w\-\.]+):\s*$', line)
        if m:
            cur = m.group(1)
            prov[cur] = {'behavior': None, 'items': []}
            continue
        if cur is None:
            continue
        m = re.match(r'^    behavior:\s*(\S+)', line)
        if m:
            prov[cur]['behavior'] = m.group(1)
            continue
        m = re.match(r'^    - (.+)$', line)
        if m:
            prov[cur]['items'].append(m.group(1).strip())
    return prov


def load_cn_services():
    """Reads the curated China-service suffixes.

    Comments and blank lines are ignored; duplicates are removed and the result
    is sorted so a regenerated file does not depend on the order lines happen to
    appear in. The `cn` TLD is in the list itself: every .cn host is a domestic
    destination, which is what `geosite:cn` means in the reference clients.

    Every entry must be a bare lowercase suffix (`[a-z0-9.-]`); anything else —
    a stray `*`/`+.` prefix, an inline comment, whitespace or an IDN — fails the
    run instead of quietly becoming a rule the shipped catalogue cannot express.
    """
    items = []
    pattern = re.compile(r'^[a-z0-9.\-]+$')
    with io.open(CN_SERVICES, encoding='utf-8') as f:
        for number, line in enumerate(f, start=1):
            value = line.strip()
            if not value or value.startswith('#'):
                continue
            value = value.lower()
            if not pattern.match(value):
                sys.exit(
                    'tools/data/cn_services.txt:%d: invalid suffix %r - '
                    'expected [a-z0-9.-] only' % (number, value)
                )
            items.append(value)
    return sorted(set(items))


def to_rules(items, behavior):
    """将 Clash 规则集条目转换为 Halo 内联规则。

    精确域名写入 domain，后缀写入 domain_suffix。
    native/mihomo/routing.go 将后缀转换为 Mihomo 的 +.suffix 格式。
    """
    if behavior == 'ipcidr':
        return [{'ip_cidr': items}]
    suffix, exact = [], []
    for item in items:
        value = item.strip()
        if not value:
            continue
        if value.startswith('+.') or value.startswith('*.'):
            suffix.append(value[2:])
        elif value.startswith('.'):
            suffix.append(value[1:])
        else:
            exact.append(value)
    out = []
    if exact:
        out.append({'domain': exact})
    if suffix:
        out.append({'domain_suffix': suffix})
    return out


def main():
    prov = parse_providers()
    cn = load_cn_services()
    if not cn:
        raise SystemExit(f'{CN_SERVICES} 没有任何域名')
    prov['geosite-cn'] = {
        'behavior': 'domain',
        'items': ['+.' + value for value in cn],
    }
    missing = [t for t in ORDER if t not in prov]
    if missing:
        raise SystemExit(f'参考配置缺少这些规则集: {missing}')

    entries = []
    for tag in ORDER:
        info = prov[tag]
        rules = to_rules(info['items'], info['behavior'])
        count = sum(len(next(iter(r.values()))) for r in rules)
        entries.append(
            {
                'tag': tag,
                'label': LABELS.get(tag, tag),
                'kind': 'ip' if info['behavior'] == 'ipcidr' else 'domain',
                'count': count,
                'rules': rules,
            }
        )

    total = sum(e['count'] for e in entries)

    with io.open(OUT,'w',encoding='utf-8',newline='\n') as f:
        json.dump(entries,f,ensure_ascii=False,separators=(',',':'))
        f.write('\n')
    size = os.path.getsize(OUT)
    print(f'wrote {OUT}: {len(entries)} rule sets, {total} entries, {size/1024:.0f} KB')


if __name__ == '__main__':
    main()
