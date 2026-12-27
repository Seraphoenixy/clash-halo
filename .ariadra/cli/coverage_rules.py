"""按项目选择的范围检查实现关联及适配器提供的配置名称。"""

from collections import defaultdict
from fnmatch import fnmatchcase
import json
from pathlib import PurePosixPath
import re
import sys

from catalog import kind_of, local, unique_mapping, walk_files
from discovery import HEADING, markdown


def read_settings(root, filename):
    if filename is None:
        raise ValueError("coverage.settings 需要 --facts 文件或 --facts -")
    if filename == "-":
        raw = sys.stdin.buffer.read()
    else:
        path = local(root, filename)
        if not path.is_file():
            raise ValueError(f"--facts 需要项目内文件 {filename}")
        raw = path.read_bytes()
    try:
        data = json.loads(raw.decode("utf-8-sig"), object_pairs_hook=unique_mapping)
    except (ValueError, RecursionError) as exc:
        raise ValueError(f"--facts JSON 解析失败 {exc}") from exc
    if (not isinstance(data, dict) or set(data) != {"settings"}
            or not isinstance(data["settings"], list) or not data["settings"]):
        raise ValueError("--facts 需要含非空 settings 列表的对象")
    for index, fact in enumerate(data["settings"]):
        if (not isinstance(fact, dict) or set(fact) != {"path", "line", "key"}
                or type(fact["line"]) is not int or fact["line"] < 1
                or not isinstance(fact["key"], str) or not fact["key"].strip()):
            raise ValueError(f"--facts settings[{index}] 需要 path、正整数 line 和非空 key")
        local(root, fact["path"])
    return data["settings"]


def table_names(path, settings):
    """只接受完整表格的数据行。指定标题下的子节沿用所属范围。"""
    names = defaultdict(set)
    reserved = set(settings.get("sections", {}).values())
    stack = []
    width = 0
    header = None
    for _, raw in markdown(path):
        heading = HEADING.match(raw)
        if heading:
            level = len(heading[1])
            while stack and stack[-1][0] >= level:
                stack.pop()
            if heading[2].strip() in reserved:
                stack.append((level, heading[2].strip()))
        line = raw.strip()
        if not line.startswith("|"):
            width, header = 0, None
            continue
        cells = [cell.strip() for cell in re.split(r"(?<!\\)\|", line[1:].removesuffix("|"))]
        if not width:
            if (header == len(cells) and len(cells) >= 2
                    and all(re.fullmatch(r":?-+:?", c) for c in cells)):
                width = len(cells)
            header = len(cells)
            continue
        if len(cells) != width or width != settings.get("columns", width) or not all(cells):
            continue
        section = stack[-1][1] if stack else None
        for token in re.findall(r"\x60([^\x60]+)\x60", line):
            names[section].add(token)
            names[section].add(PurePosixPath(token).name)
    return names


def source_paths(root, rule, errors):
    directory = local(root, rule["root"])
    if not directory.is_dir():
        errors.append(f"覆盖目录缺失 {rule['root']}")
        return
    for path in sorted(walk_files(root, directory)):
        if (any(fnmatchcase(path.name, p) for p in rule.get("include", ["*"]))
                and not any(fnmatchcase(path.name, p) for p in rule.get("exclude", []))):
            name = path.relative_to(root).as_posix()
            if local(root, name).is_file():
                yield name


def check_coverage(catalog, active, errors, facts):
    rules, root = catalog.coverage, catalog.root
    if facts is not None and "settings" not in rules:
        raise ValueError("--facts 需要配置 coverage.settings")
    # 每个实现位置只关联该设计条目自身的需求，不能由同一分册的其他条目补足。
    mapped = defaultdict(set)
    for key, record in catalog.records.items():
        if kind_of(key) == "ARCH":
            for path in record["source"]:
                mapped[record["document"], path].update(active.intersection(record["links"]))

    required = set()
    for rule in rules.get("sources", []):
        document = rule["document"]
        if document not in catalog.documents:
            errors.append(f"覆盖规则的设计文件缺失或未纳入扫描 {document}")
        for path in source_paths(root, rule, errors):
            required.add((document, path))

    bindings = rules.get("bindings", [])
    for rule in bindings:
        document, path, req = rule["document"], rule["path"], rule["requirement"]
        if req not in mapped.get((document, path), ()):
            errors.append(f"{document} 未在同一设计条目关联 {req} 与 {path}")

    keys, settings_paths = set(), set()
    if "settings" in rules:
        settings = rules["settings"]
        document = settings["document"]
        entries = read_settings(root, facts)
        if document not in catalog.documents:
            errors.append(f"配置设计缺失或未纳入扫描 {document}")
            names = {}
        else:
            names = table_names(local(root, document), settings)
        sections = settings.get("sections", {})
        prefixes = sorted(sections, key=len, reverse=True)
        for item in entries:
            path, line, key = item["path"], item["line"], item["key"]
            required.add((document, path))
            keys.add(key)
            settings_paths.add(path)
            if not local(root, path).is_file():
                errors.append(f"{path}:{line} 配置来源文件缺失")
            section = next((sections[p] for p in prefixes if path.startswith(p + "/")), None)
            if key not in names.get(section, ()):
                target = document + ("#" + section if section else "")
                errors.append(f"{path}:{line} 缺少配置说明 {key}，请更新 {target}")

    for document, path in sorted(required - mapped.keys()):
        errors.append(f"{path} 未在 {document} 登记实现位置")
    files = {path for _, path in required} | {rule["path"] for rule in bindings}
    return {"files": len(files), "bindings": len(bindings),
            "settings": len(keys), "settings_files": len(settings_paths)}
