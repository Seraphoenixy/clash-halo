"""读取目标项目资料，从原件提取条目位置和关联。"""

from collections import defaultdict
from dataclasses import dataclass, field
import json
import os
from pathlib import Path, PureWindowsPath
import re

from discovery import (HEADING, IGNORED, applicable_keys, content,
                       heading_title, markdown, module_rows, references, requirement_chapters,
                       sections, sibling_documents)


CONFIG = ".ariadra/config.json"
IDENTIFIER = re.compile(r"(REQ|ARCH|ADR)-([0-9]+)")


def unique_mapping(pairs):
    result = {}
    for name, value in pairs:
        if name in result:
            raise ValueError(f"字段重复 {name}")
        result[name] = value
    return result


def local(root, name):
    if (not isinstance(name, str) or not name.strip() or "\\" in name
            or ":" in name or "\0" in name or PureWindowsPath(name).drive
            or any(part in ("", ".", "..") for part in name.split("/"))):
        raise ValueError(f"需要项目内使用 / 分隔的相对路径 {name!r}")
    path = root / name
    if not path.resolve().is_relative_to(root):
        raise ValueError(f"路径超出项目 {name}")
    return path


def record(name, section):
    where = f"{name}:{section.line}"
    key = section.key
    if "#" not in key:
        match = IDENTIFIER.fullmatch(key)
        number = int(match[2]) if match else 0
        if number == 0 or match[2] != f"{number:03d}":
            raise ValueError(f"{where} 编号格式错误 {key}")
    return dict(id=key, title=section.title, document=name,
                location=where, links=[], source=[])


@dataclass
class Catalog:
    root: Path
    instructions: list[str]
    items: list[str] = field(default_factory=list)
    coverage: dict = field(default_factory=dict)
    records: dict[str, dict] = field(default_factory=dict)
    errors: list[tuple[str | None, str]] = field(default_factory=list)
    evidence: list[dict] = field(default_factory=list)
    missing_documents: list[str] = field(default_factory=list)
    documents: set[str] = field(default_factory=set)
    module_paths: dict[str, tuple[str, ...]] = field(default_factory=dict)
    abstract_modules: set[str] = field(default_factory=set)
    modules: dict[str, tuple[str, bool]] = field(default_factory=dict)
    outlines: dict[str, list[tuple[int, str]]] = field(default_factory=dict)
    requirement_indexes: dict[str, dict[str, str]] = field(default_factory=dict)

    def diagnostics(self, scope=None):
        """读取范围缺失影响所有查询，其余问题按条目或文件定位。"""
        return [message for key, message in self.errors
                if scope is None or key is None or key in scope]

    def add(self, item):
        key = item["id"]
        if key in self.records:
            raise ValueError(f"编号重复 {key} {self.records[key]['location']} 与 {item['location']}")
        self.records[key] = item

    def next_id(self, kind):
        """只查询当前原件。未编号章节不占号。"""
        if self.missing_documents:
            raise ValueError(f"资料路径缺失，无法分配编号 {self.missing_documents}")
        numbers = (int(match[2]) for key in self.records
                   if (match := IDENTIFIER.fullmatch(key)) and match[1] == kind)
        return f"{kind}-{max(numbers, default=0) + 1:03d}"


def validate_coverage(root, rules):
    def fields(obj, required, optional=()):
        if not isinstance(obj, dict) or not set(required) <= obj.keys() <= set(required) | set(optional):
            raise ValueError(f"{CONFIG} coverage 字段缺失或未知，必填 {required}，可选 {optional}")

    fields(rules, (), ("sources", "bindings", "settings"))
    for group in ("sources", "bindings"):
        entries = rules.get(group, [])
        if not isinstance(entries, list):
            raise ValueError(f"{CONFIG} coverage.{group} 需要列表")
        for rule in entries:
            if group == "sources":
                fields(rule, ("root", "document"), ("include", "exclude"))
                local(root, rule["root"])
                for option in ("include", "exclude"):
                    patterns = rule.get(option, ["*"] if option == "include" else [])
                    if (not isinstance(patterns, list) or (option == "include" and not patterns)
                            or any(not isinstance(p, str) or not p.strip() or "/" in p or "\\" in p
                                   for p in patterns) or len(set(patterns)) != len(patterns)):
                        raise ValueError(f"{CONFIG} coverage.sources.{option} 需要不重复的文件名模式")
            else:
                fields(rule, ("path", "document", "requirement"))
                local(root, rule["path"])
                req = rule["requirement"]
                if not isinstance(req, str) or not re.fullmatch(r"REQ-\d{3,}", req):
                    raise ValueError(f"{CONFIG} coverage.bindings 需要需求编号")
            local(root, rule["document"])
    if "settings" in rules:
        settings = rules["settings"]
        fields(settings, ("document",), ("columns", "sections"))
        local(root, settings["document"])
        columns = settings.get("columns", 2)
        if type(columns) is not int or columns < 2:
            raise ValueError(f"{CONFIG} coverage.settings.columns 需要至少为 2 的整数")
        sections = settings.get("sections", {})
        if not isinstance(sections, dict):
            raise ValueError(f"{CONFIG} coverage.settings.sections 需要目录与标题的对应关系")
        for directory, title in sections.items():
            local(root, directory)
            if not isinstance(title, str) or not title.strip() or title != title.strip():
                raise ValueError(f"{CONFIG} coverage.settings.sections 需要非空标题")


def configuration(root):
    path = local(root, CONFIG)
    config = {}
    if path.exists():
        try:
            config = json.loads(path.read_text(encoding="utf-8-sig"), object_pairs_hook=unique_mapping)
        except (ValueError, RecursionError) as exc:
            raise ValueError(f"{CONFIG} 解析失败 {exc}") from exc
        if not isinstance(config, dict):
            raise ValueError(f"{CONFIG} 需要 JSON 对象")
        for key, names in config.items():
            if key == "coverage":
                validate_coverage(root, names)
                continue
            if key == "items":
                if (not isinstance(names, list) or not names
                        or any(not isinstance(n, str) or not n.strip() or n != n.strip()
                               for n in names) or len(set(names)) != len(names)):
                    raise ValueError(f"{CONFIG} 的 items 需要不重复的非空配置项名称列表")
                continue
            if key not in {"documents", "instructions"}:
                raise ValueError(f"{CONFIG} 未知字段 {key}")
            if (not isinstance(names, list)
                    or any(not isinstance(n, str) or not n.strip() for n in names)
                    or len(set(names)) != len(names)):
                raise ValueError(f"{CONFIG} 的 {key} 需要无重复的非空字符串列表")
            for name in names:
                local(root, name)
    if "documents" not in config:
        names = ["docs", "requirements.md", "design.md", "decisions",
                 "SRS.md", "SAD.md", "architecture.md"]
        names.extend(p.name for p in sorted(root.glob("ADR-*.md")))
        config["documents"] = [n for n in names if (root / n).exists()]
    if "instructions" not in config:
        config["instructions"] = ["AGENTS.md"] if (root / "AGENTS.md").exists() else []
    return config


def walk_files(root, path):
    """跳过目录链接、构建产物和嵌套项目。"""
    def fail(error):
        raise error

    if path.is_file():
        yield path
        return
    for current, dirs, files in os.walk(path, onerror=fail):
        here = Path(current)
        parent = here.resolve()
        dirs[:] = sorted(d for d in dirs if d not in IGNORED
                          and not (here / d).is_symlink()
                          and (here / d).resolve() == parent / d
                          and not (here / d / CONFIG).is_file()
                          and not (here / d / ".git").exists())
        for f in sorted(files):
            yield here / f


def requirement_index(catalog, path, lines, files):
    """只登记总入口指向同目录分册的链接，不扩大配置指定的扫描范围。"""
    index = path.relative_to(catalog.root).as_posix()
    members = {}
    for number, label, name in sibling_documents(lines):
        if name == path.name:
            continue
        target = path.parent / name
        member = target.relative_to(catalog.root).as_posix()
        if target not in files:
            catalog.missing_documents.append(member)
            catalog.errors.append((index, f"{index}:{number} 需求分册缺失或未纳入扫描 {member}"))
        if member in members and members[member] != label:
            catalog.errors.append((index, f"{index}:{number} 同一需求分册对应多个名称 {member}"))
        members[member] = label
    catalog.requirement_indexes[index] = members


def read_catalog(root):
    config = configuration(root)
    catalog = Catalog(root, config["instructions"], config.get("items", []),
                      coverage=config.get("coverage", {}))
    files = set()
    for name in config["documents"]:
        path = local(root, name)
        if path.exists():
            files.update(p for p in walk_files(root, path)
                         if p.suffix.lower() == ".md")
        else:
            catalog.missing_documents.append(name)
            catalog.errors.append((None, f"资料路径缺失 {name}"))
    entries = []
    modules = []
    for path in sorted(files):
        name = path.relative_to(root).as_posix()
        local(root, name)
        catalog.documents.add(name)
        lines = list(markdown(path))
        if path.parent.name == "requirements" and path.name == "requirements.md":
            requirement_index(catalog, path, lines, files)
        rows = list(module_rows(name, lines))
        modules.extend((name, row) for row in rows)
        row_numbers = {row.line for row in rows}
        parts = list(sections(name, [(i, line) for i, line in lines if i not in row_numbers]))
        entries.extend((name, section) for section in parts)
        if (name in catalog.requirement_indexes or any(part.key.startswith("REQ-") for part in parts)
                or any(content(raw).startswith("适用条款") for _, raw in lines)):
            catalog.outlines[name] = lines
    for name, section in entries:
        catalog.add(record(name, section))
    numbered = {key for key in catalog.records if key.startswith("ARCH-") and "#" not in key}
    registered = set()
    for name, row in modules:
        if row.key in registered:
            raise ValueError(f"{name}:{row.line} 模块重复 {row.key}")
        registered.add(row.key)
        catalog.module_paths[row.key] = row.module_path
        if not row.declares_source:
            catalog.abstract_modules.add(row.key)
        purpose = row.body[0][1].removeprefix("内部用途，")
        internal = purpose != row.body[0][1] and bool(purpose.strip())
        catalog.modules[row.key] = (f"{name}:{row.line}", internal)
        if row.key not in numbered or catalog.records[row.key]["document"] != name:
            catalog.add(record(name, row))
    add_applicability(catalog)
    add_references(catalog, entries + modules)
    return catalog


def add_applicability(catalog):
    """跨端引用只标记使用位置，不把同节的其他需求连到该编号。"""
    definitions = {entry["location"]: key for key, entry in catalog.records.items()
                   if key.startswith("REQ-")}
    owners = {}
    shared = []
    for document, lines in catalog.outlines.items():
        item = ""
        for number, raw in lines:
            heading = HEADING.match(raw)
            if heading and len(heading[1]) <= 2:
                item = heading_title(heading[2]) if len(heading[1]) == 2 else ""
                if item.startswith(("附录", "待确认事项")):
                    item = ""
            if not item:
                continue
            where = f"{document}:{number}"
            if where in definitions:
                owners[definitions[where]] = item
            elif not heading and (text := content(raw)).startswith("适用条款"):
                shared.extend((document, where, item, key) for key in applicable_keys(text))
    for document, where, item, key in shared:
        if key not in owners:
            catalog.errors.append((document, f"{where} 适用条款未在交付范围内定义 {key}"))
        elif owners[key] == item:
            catalog.errors.append((document, f"{where} 适用条款重复引用本配置项 {key}，同端引用直接写入正文"))
        else:
            catalog.evidence.append(dict(id=key, field="applicability", target=item, location=where))


def add_references(catalog, entries):
    documents = defaultdict(list)
    definitions = defaultdict(lambda: defaultdict(list))
    for key, item in catalog.records.items():
        documents[item["document"]].append(key)
        if key.startswith("REQ-"):
            definitions[item["document"]][int(item["location"].rsplit(":", 1)[1])].append(key)
    for usage in catalog.evidence:
        if usage["field"] == "applicability":
            file, line = usage["location"].rsplit(":", 1)
            definitions[file][int(line)].append(usage["id"])
    chapters = {name: requirement_chapters(lines, definitions[name])
                for name, lines in catalog.outlines.items()}

    for name, section in entries:
        encountered = set()
        for kind, value, line in references(section):
            where = f"{name}:{line}"
            if kind == "link":
                destination, anchor, source = value
                if section.module and not source and not IDENTIFIER.fullmatch(anchor.upper()):
                    target = link_path(catalog, section.key, destination, where)
                    keys = chapters.get(target, {}).get(anchor.casefold())
                    if not keys:
                        catalog.errors.append((section.key, f"{where} 未找到有效需求章节 {target}#{anchor}"))
                    for ref in keys or ():
                        if ("id", ref, line) not in encountered:
                            encountered.add(("id", ref, line))
                            connect(catalog, section.key, ref, where)
                    continue
                target = resolve_link(catalog, documents, section.key, *value, where)
                if not target:
                    continue
                kind, value = target
            if (kind, value, line) in encountered:
                continue
            encountered.add((kind, value, line))
            if kind == "id":
                connect(catalog, section.key, value, where)
            else:
                local(catalog.root, value)
                associate(catalog, section.key, kind, value, where)


def link_path(catalog, owner, destination, where):
    if destination.startswith(("/", "\\")) or "\\" in destination:
        raise ValueError(f"{where} 链接需要相对路径 {destination}")
    root = catalog.root
    path = root / catalog.records[owner]["document"]
    if destination:
        path = path.parent / destination
    try:
        target = path.resolve().relative_to(root).as_posix()
    except ValueError as exc:
        raise ValueError(f"{where} 链接超出项目 {destination}") from exc
    if target != ".":
        local(root, target)
    return target


def resolve_link(catalog, documents, owner, destination, anchor, source, where):
    target = link_path(catalog, owner, destination, where)
    if target == ".":
        return None
    path = catalog.root / target
    if source and destination:
        return "source", target
    if target in documents:
        keys = documents[target]
        if anchor:
            for key in keys:
                title = catalog.records[key]["title"]
                slug = re.sub(r"[^\w\s-]", "", title).replace(" ", "-")
                candidates = (key, title, slug, f"{key}-{slug}")
                if anchor.casefold() in {s.casefold() for s in candidates}:
                    return "id", key
            if IDENTIFIER.fullmatch(anchor.upper()):
                catalog.errors.append((owner, f"{where} 文档中未找到编号 {target}#{anchor}"))
                return None
        if len(keys) == 1 and destination:
            return "id", keys[0]
        return None
    if path.suffix.lower() == ".md":
        if not path.is_file():
            catalog.errors.append((owner, f"{where} 文档链接缺失 {target}"))
        return None
    if kind_of(owner) == "ARCH" and (path.suffix or path.is_file()):
        return "source", target
    return None


def associate(catalog, key, field, value, where):
    values = catalog.records[key][field]
    if value not in values:
        values.append(value)
    catalog.evidence.append(dict(id=key, field=field, target=value, location=where))


def kind_of(key):
    return "ARCH" if "#" in key else key.partition("-")[0]


def connect(catalog, key, ref, where):
    if key == ref:
        return
    if ref not in catalog.records:
        catalog.errors.append((key, f"{where} {key} 引用不存在 {ref}"))
        return
    # 双向引用按 ADR → ARCH → REQ 归入同一条关联。
    order = {"REQ": 0, "ARCH": 1, "ADR": 2}
    if order[kind_of(key)] < order[kind_of(ref)]:
        key, ref = ref, key
    associate(catalog, key, "links", ref, where)
