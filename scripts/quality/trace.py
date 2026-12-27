"""从实际声明生成 Ariadra 输入。只读检查工作区，反例使用内存副本。"""
from pathlib import Path
import ast
import json
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
DESIGN = 'docs/design/'
DETAIL = DESIGN + '02-详细设计/'
ARCH = DESIGN + '01-架构设计/1.3-工程结构与部署.md'
SETTINGS = DESIGN + '03-专项设计/3.3-配置设计.md'
API = DESIGN + '03-专项设计/3.1-接口设计.md'
LABELS = 'scripts/quality/cases.json'
CLI = [sys.executable, '-X', 'utf8', '-B', '.ariadra/cli/ariadra.py', '--root', '.']


def read(name):
    return (ROOT / name).read_text(encoding='utf-8-sig')


def inventory():
    raw = subprocess.check_output(['git', 'ls-files', '--cached', '--others',
                                   '--exclude-standard', '-z'], cwd=ROOT)
    return sorted(p for p in raw.decode().split('\0') if p and (ROOT / p).is_file())


def declarations(name, source):
    if name.endswith('_test.go'):
        pattern = r'^func\s+(Test(?!Main\b)[A-Z0-9_]\w*)\s*\('
    elif name.endswith('.rs'):
        pattern = r'^\s*#\[(?:tokio::)?test\]\s*(?:#\[[^\n]*\]\s*)*(?:async\s+)?fn\s+(\w+)'
    elif name.endswith(('.test.ts', '.test.tsx', '.spec.ts', '.spec.tsx')):
        pattern = r"""^\s*(?:it|test)(?:\.(?:skip|only|todo|concurrent|each\([^)]*\)))*\s*\(\s*["'\x60]([^"'\x60]+)"""
    elif name.endswith('.py') and Path(name).name.startswith('test_'):
        return [(node.lineno, node.name) for node in ast.walk(ast.parse(source))
                if isinstance(node, (ast.AsyncFunctionDef, ast.FunctionDef)) and node.name.startswith('test_')]
    else:
        return []
    return [(source.count('\n', 0, m.start(1)) + 1, m[1]) for m in re.finditer(pattern, source, re.M)]


def cases(paths, labels):
    result = {}
    for path in paths:
        if not path.endswith(('.rs', '_test.go', '.test.ts', '.test.tsx', '.spec.ts', '.spec.tsx', '.py')):
            continue
        for line, title in declarations(path, read(path)):
            tag = labels.get(path, {}).get(title, '')
            result.setdefault(path, []).append(dict(line=line, title=title, tag=tag))
    return result


def facts(paths):
    rows = []
    for p in paths:
        if not p.endswith(('.rs', '.kt', '.go')) or p.endswith(('_test.go', '/tests.rs')):
            continue
        t = read(p)
        patterns = []
        if p.endswith('.rs'):
            patterns += [r'(?<![.\w])(?:get|set)\(\s*&?(?:c|tx),\s*"([^"]+)"', r'const KEY: &str = "([^"]+)"']
        if p.endswith(('VpnPlugin.kt', 'HaloVpnService.kt')):
            patterns.append(r'"([a-zA-Z0-9_.-]+\.json)"')
        if p.endswith(('/app.go','/upgrade_windows.go','/storage.rs','/platform.rs')):
            patterns.append(r'"(runtime\.json|active\.json|tray-request\.json|upgrade-proxy\.json|clash-halo\.db|portable\.flag)"')
        for pat in patterns:
            for m in re.finditer(pat, t):
                rows.append(dict(path=p, key=m[1], line=t.count('\n', 0, m.start(1)) + 1))
        if p == 'src-tauri/src/config.rs':
            for m in re.finditer(r'\b(?:get|port)\("([^"]+)"', t):
                rows.append(dict(path=p, key='routing.'+m[1], line=t.count('\n', 0, m.start(1))+1))
            block = re.search(r'for key in \[(.*?)\]\s*\{\s*let db_key = match key \{(.*?)\};', t, re.S)
            require(block, '无法识别路由持久化字段列表')
            aliases = dict(re.findall(r'"(\w+)"\s*=>\s*"([^"]+)"', block[2]))
            for field in re.finditer(r'"(\w+)"', block[1]):
                rows.append(dict(path=p, key='routing.'+aliases.get(field[1], field[1]),
                                 line=t.count('\n', 0, block.start(1)+field.start())+1))
    return {'settings': rows}


def call(args, data):
    run = subprocess.run(CLI + args, cwd=ROOT, capture_output=True,
                         input=json.dumps(data).encode('utf8'))
    if run.returncode not in (0, 1) or not run.stdout:
        raise RuntimeError(run.stderr.decode('utf8'))
    report = json.loads(run.stdout)
    if run.returncode and not report.get('errors'):
        raise RuntimeError(run.stdout.decode('utf8'))
    return report


def require(condition, msg):
    if not condition:
        raise ValueError(msg)


def check_pair(text, name):
    groups = re.findall(r'^## (.+?)\n(.*?)(?=^## |\Z)', text, re.M | re.S)
    pairs = 0
    for title, section in groups:
        if title in ('验证边界', '列表字段与采样依据'):
            continue
        graphs = re.findall(r'^### ([^\n]+)\n(.*?)^```mermaid\n(.*?)^```', section, re.M | re.S)
        require([g[0] for g in graphs] == [title+'数据流图', title+'控制流图'], f'{name} {title} 功能图缺失')
        for _, intro, code in graphs:
            require(intro.strip() and '-->' in code, f'{title} 图前说明或连线缺失')
        require('%% ariadra:dataflow' in graphs[0][2] and '-->|否|' in graphs[1][2],
                f'{name} {title} 缺少数据流标识或条件出口')
        pairs += 1
    require(pairs, f'{name} 没有功能图')
    return pairs


def check_tree(paths, text):
    raw = re.search(r'```text\nclash-halo/.*?\n(.*?)\n```', text, re.S)[1]
    stack, seen, numbered = [], set(), []
    for row in raw.splitlines():
        match = re.fullmatch(r'((?:   |│  )*)[├└]─ ([^ /]+/?) +(.+)', row)
        require(match, f'工程结构行无效 {row}')
        depth = len(match[1]) // 3
        require(depth <= len(stack), f'工程结构层级错误 {row}')
        stack = stack[:depth]
        p = ''.join(stack) + match[2]
        path = ROOT / p
        require(p not in seen and (path.is_dir() if p.endswith('/') else path.is_file()), f'工程路径错误 {p}')
        seen.add(p)
        if match[3].startswith('['):
            numbered.append((match[3].split()[0], p))
        if p.endswith('/'):
            stack.append(match[2])
    require(numbered == re.findall(r'^\*\*(\[\d+\]) `([^`]+)`\*\*', text, re.M), '工程树编号与说明不一致')
    for p in paths:
        if p.endswith(('.rs','.tsx','.ts','.go','.c','.kt','.kts','.sql','.nsi','.py','.ps1','.mjs')):
            folder = Path(p).parent.as_posix()
            require(folder == '.' or folder+'/' in seen, '源码目录未登记 '+folder)


def verify(paths, tests, labels):
    problems = []
    for p, names in labels.items():
        stale = set(names) - {case['title'] for case in tests.get(p, [])}
        if stale:
            problems.append(f'{p} 失效用例 {sorted(stale)}')
    config = facts(paths)
    for args, data in [(['check','--cases','-'], tests),
                       (['check','--consistency','--facts','-','--module-graphs','--links','README.md'], config)]:
        report = call(args, data)
        problems.extend(report['errors']+report['warnings'])
    require(not problems, '\n'.join(problems))
    tree = read(ARCH)
    check_tree(paths, tree)
    for p in paths:
        if p.startswith(('src/','src-tauri/','native/','installer/','tools/','scripts/')) and p.endswith(
                ('.rs','.ts','.tsx','.kt','.java','.kts','.go','.css','.sql','.c','.nsi','.ps1','.py','.mjs')):
            if p.endswith(('_test.go','/tests.rs','.test.ts','.test.tsx','.spec.ts','.spec.tsx')) or Path(p).name.startswith('test_'):
                continue
            require('`'+p+'`' in tree, '实现位置未登记 '+p)
    detail = [p for p in paths if p.startswith(DETAIL) and p.endswith('.md')]
    index = read(DESIGN+'design.md')
    for p in paths:
        if p.startswith(DESIGN) and p != DESIGN+'design.md' and p.endswith('.md'):
            require(p[len(DESIGN):] in index and '](../design.md)' in read(p), '分册往返链接缺失 '+p)
    pairs = sum(check_pair(read(p), p) for p in detail)
    for path in detail:
        topic = read(path)
        require(not re.search(r'^#+ .*\\[0-9]', topic, re.M), '标题包含未替换的引用 '+path)
        require('关联需求 REQ-' in topic and '实现位置 `' in topic and '## 验证边界' in topic,
                '缺少需求或实现或验证边界 '+path)
        for heading in re.findall(r'^### (.+流图)$', topic, re.M):
            require(path[len(DESIGN):]+'#'+heading.lower()+')' in index, '总入口未链接 '+heading)
    require(pairs == report['consistency']['diagrams']['dataflow'], '数据流图数量与功能图不匹配')
    for source in ('docs/requirements/01-Windows端.md', 'docs/requirements/02-Android端.md'):
        for dest in re.findall(r'\]\(([^)]+)\)', read(source)):
            require(dest.startswith('#') or dest.split('#')[0] in
                    ('requirements.md','01-Windows端.md','02-Android端.md'), f'需求反向引用 {dest}')
    rules = json.loads(read('src-tauri/src/rules.json'))
    tags = {r['tag'] for r in rules}
    require(len(tags) == len(rules) == 19, '内置集合数量或标签异常')
    require(all(r['count'] == sum(len(values) for rule in r['rules'] for values in rule.values())
                for r in rules), '内置集合数量不符')
    renders = read('src-tauri/src/config.rs')
    defaults = dict(re.findall(r'(?:get|port)\("(\w+(?:\.v1)?)",\s*("[^"]*"|\d+)\)', renders))
    documented = dict(re.findall(r'^\| `routing\.([^`]+)` \| ([^|]+?) \|', read(SETTINGS), re.M))
    for field, literal in defaults.items():
        if field == 'rules' and literal == '""':
            continue
        require(documented.get(field) == literal.strip('"'), '路由默认值不符 '+field)
    source = read('src-tauri/src/lib.rs')
    commands = source.split('fn dispatch(', 1)[1].split('#[tauri::command]', 1)[0]
    ops = set(re.findall(r'"([A-Za-z][\w.]*)"\s*(?:=>|\|)', commands))
    ops.update(re.findall(r'"([A-Za-z][\w.]*)"', source.split('matches!(op.as_str(),', 1)[1].split(')', 1)[0]))
    ops.update(re.findall(r'"(unlock\.\w+)"\s*=>', read('src-tauri/src/unlock/mod.rs')))
    require(ops and not [op for op in ops if '`'+op+'`' not in read(API)], '界面命令未登记')
    actions = set(re.findall(r'^\s*Action\w+\s*=\s*"([^"]+)"',
                             read('native/windows/internal/contract/contract.go'), re.M))
    missing = [a for a in actions if '`'+a+'`' not in read(API)]
    require(actions and not missing, f'宿主动作未登记 {missing}')
    pages = re.findall(r'id: "[a-z]+", name: "([^"]+)"', read('src/main.tsx'))
    services = re.findall(r'\("[a-z_]+", "([^"]+)"\)', read('src-tauri/src/unlock/checks.rs').split('];')[0])
    for name in ['01-Windows端','02-Android端']:
        req = read('docs/requirements/'+name+'.md')
        require(pages and services and all(x in req for x in pages+services), f'{name} 页面或站点清单不一致')
    reqs = {key for path in paths if path.startswith('docs/requirements/') and path.endswith('.md')
            for key in re.findall(r'^REQ-\d+', read(path), re.M)}
    linked = {key for group in tests.values() for row in group
              for key in re.findall(r'REQ-\d+', row['tag'])}
    engineering = sum('工程检查' in row['tag'] for group in tests.values() for row in group)
    return {**report['consistency'], 'featurePairs':pairs, 'actions':len(actions), 'uiOps':len(ops),
            'engineeringCases':engineering, 'requirementsWithCases':len(linked),
            'requirementsWithoutCases':sorted(reqs-linked),
            'settingFacts':len(config['settings']), 'tests':sum(map(len, tests.values()))}


def main():
    paths = inventory()
    labels = json.loads(read(LABELS))
    tests = cases(paths, labels)
    if sys.argv[1:] and sys.argv[1] == 'impact':
        report = call(['impact','--cases','-',*sys.argv[2:]], tests)
    else:
        report = verify(paths, tests, labels)
    print(json.dumps(report, ensure_ascii=False, indent=2))


if __name__ == '__main__':
    try:
        main()
    except (ValueError, RuntimeError) as e:
        sys.exit(str(e))
