"""在隔离目录核对真实入口、反例与恢复结果。"""
import shutil
import subprocess
import sys
from pathlib import Path
from tempfile import TemporaryDirectory

from trace import ROOT, DETAIL, SETTINGS, inventory, declarations, check_pair, require


def replace_once(path, original, new):
    content = path.read_text('utf8')
    require(content.count(original) == 1, f'反例定位不唯一 {path} {original}')
    path.write_text(content.replace(original, new), 'utf8')


def check():
    for file, snippet in [
        ('x_test.go', 'func TestA(t *testing.T) {}\nfunc TestB(t *testing.T) {}'),
        ('x.rs', '#[test]\nfn a() {}\n#[test]\n#[ignore]\nfn b() {}'),
        ('x.test.ts', 'it("a", fn);\ntest.skip("b", fn);'),
        ('test_x.py', 'def test_a(): pass\ndef test_b(): pass'),
    ]:
        require(len(declarations(file, snippet)) == 2, '用例发现遗漏 ' + file)

    doc = (ROOT / DETAIL / '2.3-节点管理.md').read_text('utf8')
    try:
        check_pair(doc.replace('### 导入与编辑控制流图', '### 删除的标题'), '节点管理')
    except ValueError as error:
        require('功能图缺失' in str(error), str(error))
    else:
        raise ValueError('未发现缺失的功能图')

    with TemporaryDirectory(prefix='halo-consistency-') as tmp:
        project = Path(tmp)
        for path in inventory():
            destination = project / path
            destination.parent.mkdir(parents=True, exist_ok=True)
            if path.endswith(('.md','.py','.rs','.ts','.tsx','.go','.kt','.c','.sql','.kts','.ps1','.mjs')) or path in (
                '.ariadra/config.json','scripts/quality/cases.json','src-tauri/src/rules.json'):
                shutil.copyfile(ROOT / path, destination)
            else:
                destination.touch()
        subprocess.run(['git', 'init', '-q'], cwd=project, check=True)

        def run(expected=None):
            proc = subprocess.run([sys.executable, '-X', 'utf8', '-B', 'scripts/quality/trace.py'],
                                  cwd=project, capture_output=True, encoding='utf8')
            if expected is None:
                require(proc.returncode == 0, proc.stderr)
            else:
                require(proc.returncode != 0 and expected in proc.stderr, expected + '\n' + proc.stderr)

        run()
        for path, old, new, reason in [
            ('src-tauri/src/lib.rs', 'get(c,"theme.mode","system")',
             'get(c,"theme.unknown","system")', 'theme.unknown'),
            ('src-tauri/src/config.rs', 'port("mixedPort",7890)', 'port("mixedPort",7891)', '路由默认值不符'),
            ('src-tauri/src/config.rs', '"fakeIp" => "fakeIp.v1"', '"fakeIp" => "fakeIp.new"', 'routing.fakeIp.new'),
            ('docs/requirements/01-Windows端.md', 'REQ-004　', 'REQ-003　', 'REQ-003'),
            ('docs/design/design.md', '(../requirements/requirements.md)', '(missing.md)', 'missing.md'),
            (DETAIL+'2.4-代理与内核管理.md', '`native/windows/internal/app/upgrade_windows.go`',
             '`native/windows/internal/app/app.go`', 'upgrade_windows.go'),
        ]:
            file = project / path
            replace_once(file, old, new)
            run(reason)
            shutil.copyfile(ROOT / path, file)
        f = project / 'src/client.test.ts'
        with f.open('a',encoding='utf8') as stream:
            stream.write('\nit("未标注用例", () => {});\n')
        run('未标注用例')
        shutil.copyfile(ROOT / 'src/client.test.ts', f)
        loose = project / 'src/Unregistered.ts'
        loose.write_text('export const testValue = 1;\n', encoding='utf8')
        run('Unregistered.ts')
        loose.unlink()
        run()
    print('用例发现、功能图、键名、编号、链接、关键关联、漏标及新增源码反例通过，恢复检查通过。')


if __name__ == '__main__':
    check()
