"""在普通检查之外核对交付需求、实现入口及项目内导航。"""

from collections import defaultdict
import re
from urllib.parse import unquote, urlsplit

from catalog import kind_of, local
from coverage_rules import check_coverage
from diagrams import check_diagrams
from discovery import LINK, applicable_keys, content, markdown, requirement_chapters


def check_consistency(catalog, report, extra, require_graphs=False, facts=None):
    errors = report["errors"]
    active = {key for key in catalog.records if kind_of(key) == "REQ"} - set(report["pending"])
    if not active:
        errors.append("未找到交付范围内的需求")
    designs = set()
    for key, record in catalog.records.items():
        if kind_of(key) != "ARCH":
            continue
        linked = active.intersection(record["links"])
        designs.update(linked)
        if key in catalog.modules:
            where, internal = catalog.modules[key]
            if key not in catalog.abstract_modules and not record["source"]:
                errors.append(f"{where} {key} 模块缺少实现入口")
            if not linked and not internal:
                errors.append(f"{where} {key} 模块未关联交付需求")
        elif linked and not record["source"]:
            errors.append(f"{record['location']} {key} 缺少实现入口")

    for req in sorted(active - designs):
        errors.append(f"{catalog.records[req]['location']} {req} 未关联设计")
    report["consistency"] = {
        "active": len(active),
        "modules": len(catalog.modules),
        "internal": [key for key, (_, internal) in catalog.modules.items() if internal],
        "links": check_links(catalog, extra, errors),
        "diagrams": check_diagrams(catalog, errors, require_graphs),
    }
    if catalog.coverage or facts is not None:
        report["consistency"]["coverage"] = check_coverage(catalog, active, errors, facts)


def check_links(catalog, extra, errors):
    """普通链接和图片按所在文件解析。外部地址不发起请求。"""
    files = set(catalog.documents)
    files.update(name for name in catalog.instructions if name.lower().endswith(".md"))
    for name in extra:
        if not name.lower().endswith(".md"):
            raise ValueError(f"--links 需要 Markdown 文件 {name}")
        files.add(name)

    cache = {}
    identifiers = defaultdict(set)
    for key, record in catalog.records.items():
        if "#" not in key:
            identifiers[record["document"]].add(key.casefold())
    definitions = defaultdict(lambda: defaultdict(list))
    for key, record in catalog.records.items():
        if kind_of(key) == "REQ":
            line = int(record["location"].rsplit(":", 1)[1])
            definitions[record["document"]][line].append(key)
    count = 0
    for name in sorted(files):
        source = local(catalog.root, name)
        if not source.is_file():
            errors.append(f"链接检查文件缺失 {name}")
            continue
        for number, raw in markdown(source):
            # 忽略行内代码示例，保留反引号包裹的链接标签。
            text = re.sub(r"(\x60+).*?\1", "code", raw)
            statement = content(text)
            scope = (set(applicable_keys(statement)) if name in catalog.outlines
                     and statement.startswith("适用条款") else set())
            declared = set()
            anchored = False
            for match in LINK.finditer(text.replace("![", "[")):
                href = match[2].strip("<>")
                url = urlsplit(href)
                if url.scheme or url.netloc:
                    continue
                count += 1
                where = f"{name}:{number}"
                path = unquote(url.path)
                if path.startswith("/") or "\\" in path or "\0" in path:
                    raise ValueError(f"{where} 需要项目内相对链接 {href}")
                target = (source.parent / path).resolve() if path else source.resolve()
                if not target.is_relative_to(catalog.root):
                    raise ValueError(f"{where} 链接超出项目 {href}")
                if not target.exists():
                    errors.append(f"{where} 本地链接缺失 {href}")
                    continue
                if not url.fragment or target.suffix.lower() != ".md" or not target.is_file():
                    continue
                if target not in cache:
                    document = target.relative_to(catalog.root).as_posix()
                    slugs = requirement_chapters(markdown(target), definitions[document])
                    for key in identifiers[document]:
                        slugs.setdefault(key, [key.upper()])
                    cache[target] = slugs
                anchor = unquote(url.fragment).casefold()
                if anchor not in cache[target]:
                    errors.append(f"{where} 章节链接失效 {href}")
                elif scope:
                    anchored = True
                    declared.update(cache[target][anchor])
            if anchored:
                for key in sorted(scope - declared):
                    errors.append(f"{name}:{number} 适用条款 {key} 未在所链接的章节中定义")
    return count
