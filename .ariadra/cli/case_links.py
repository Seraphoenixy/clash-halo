"""只读提取 Python 测试或读取项目提供的用例清单，按声明核对需求。"""

import ast
from collections import defaultdict
import json
import re
import sys

from catalog import local, unique_mapping, walk_files


def python_cases(path):
    text = path.read_text(encoding="utf-8-sig")
    lines = text.splitlines()
    try:
        tree = ast.parse(text, filename=str(path))
    except SyntaxError as error:
        raise ValueError(f"{path}:{error.lineno} 无法解析测试 {error.msg}") from error
    cases = []
    for node in ast.walk(tree):
        if not isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
            continue
        if not node.name.startswith("test_"):
            continue
        start = node.decorator_list[0].lineno if node.decorator_list else node.lineno
        tag = lines[start - 2].strip() if start > 1 else ""
        cases.append(dict(line=node.lineno, title=node.name, tag=tag))
    return sorted(cases, key=lambda case: case["line"])


def read_cases(root, inputs):
    cases = {}
    for name in inputs:
        path = None if name == "-" else local(root, name)
        if path is not None and path.is_dir():
            group = {}
            for file in walk_files(root, path):
                if file.match("test*.py") or file.match("*_test.py"):
                    relative = file.relative_to(root).as_posix()
                    group[relative] = python_cases(local(root, relative))
        elif path is not None and path.suffix == ".py":
            group = {name: python_cases(path)}
        else:
            raw = sys.stdin.buffer.read() if path is None else path.read_bytes()
            group = json.loads(raw.decode("utf-8-sig"), object_pairs_hook=unique_mapping)
        if not isinstance(group, dict) or not group:
            raise ValueError(f"{name} 未取得测试文件清单")
        for source, rows in group.items():
            file = local(root, source)
            if source in cases or not file.is_file() or not isinstance(rows, list):
                raise ValueError(f"{source} 测试文件重复、缺失或用例列表无效")
            size = len(file.read_text(encoding="utf-8-sig").splitlines())
            seen = set()
            for case in rows:
                if (not isinstance(case, dict) or type(case.get("line")) is not int
                        or not 1 <= case["line"] <= size
                        or not isinstance(case.get("title"), str) or not case["title"].strip()
                        or not isinstance(case.get("tag", ""), str)):
                    raise ValueError(f"{source} 用例需要有效行号、标题和字符串标注")
                key = case["line"], case["title"]
                if key in seen:
                    raise ValueError(f"{source}:{key[0]} 用例重复 {key[1]}")
                seen.add(key)
            cases[source] = rows
    return cases


def index_cases(cases, requirements, errors):
    """按需求索引测试位置，未关联测试的需求不产生诊断。"""
    index = defaultdict(list)
    for path, group in cases.items():
        if not group:
            errors.append(f"{path} 没有识别到用例或场景")
        for case in group:
            where = f"{path}#L{case['line']}"
            tag = case.get("tag", "").strip()
            if re.fullmatch(r"(?://|#) 工程检查 \S.*", tag) and "REQ-" not in tag:
                case["requirements"] = []
                continue
            if not re.fullmatch(r"(?://|#) REQ-[0-9]{3,}(?:[、 ]REQ-[0-9]{3,})*", tag):
                errors.append(f"{where} 用例缺少需求编号或标注无效 {case['title']}")
                case["requirements"] = []
                continue
            ids = list(dict.fromkeys(re.findall(r"REQ-[0-9]+", tag)))
            case["requirements"] = ids
            for req in ids:
                if req not in requirements:
                    errors.append(f"{where} 未定义需求 {req} {case['title']}")
                else:
                    index[req].append(where)
    return index
