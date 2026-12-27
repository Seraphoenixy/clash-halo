"""静态读取 Markdown 条目和引用。所有位置均从 1 开始。"""

from dataclasses import dataclass, field
from pathlib import Path
import re
from urllib.parse import unquote, urlsplit


FENCE = re.compile(r"^ {0,3}(\x60{3,}|~{3,})(.*)$")
HEADING = re.compile(r"^ {0,3}(#{1,6})\s+(.+)$")
LIST_PREFIX = re.compile(r"^ {0,3}(?:[-+*]|\d+[.)])\s+")
DECLARATION = re.compile(
    r"^(?:(?:\d+\.)*\d+[.)、]?\s+)?(?:需求\s*)?"
    r"(REQ|ARCH|ADR)-([0-9]+)(?=$|[\s:：、.．—-])[\s:：、.．—-]*(.*)$")
REFERENCE = re.compile(r"(?<![A-Za-z0-9])(?:REQ|ARCH|ADR)-[0-9]+(?![A-Za-z0-9])")
LINK = re.compile(r"(?<!!)\[([^\]]*)\]\((<[^>]+>|[^\s)]+)(?:\s+[^)]*)?\)")
RELATION = re.compile(r"^(?:关联需求|对应需求|相关需求|需求编号|需求|requirements?|implements)\s*[:：]?\s*", re.I)
PATH_FIELD = re.compile(
    r"^(实现位置|实现文件|源码|源文件|实现|source)"
    r"(?:\s*[:：]\s*|\s+)(.+)$", re.I)
IGNORED = {".git", ".ariadra", ".venv", "venv", "node_modules", "__pycache__",
           "dist", "build", "target", "vendor", ".tox", ".pytest_cache"}


@dataclass
class Section:
    key: str
    title: str
    line: int
    level: int
    body: list[tuple[int, str]] = field(default_factory=list)
    module: bool = False
    declares_source: bool = False
    module_path: tuple[str, ...] = ()


def is_design(name):
    path = Path(name)
    return (path.stem.lower() in {"design", "sad", "architecture"}
            or any(part.lower() in {"design", "architecture"} for part in path.parts[:-1])
            or "架构" in path.stem)


def module_rows(name, lines):
    """逐行解析模块职责与需求，其他表格留在所属章节。"""
    if not is_design(name):
        return
    columns = None
    for number, raw in lines:
        row = raw.strip()
        if not row.startswith("|"):
            columns = None
            continue
        cells = [cell.strip().replace("**", "") for cell in
                 re.split(r"(?<!\\)\|", row[1:].removesuffix("|"))]
        if columns is None:
            if ("对应需求" in cells and {"模块", "一级模块"} & set(cells)
                    and {"功能", "主要功能", "主要职责"} & set(cells)):
                columns = cells
            continue
        if all(re.fullmatch(r":?-+:?", cell) for cell in cells):
            continue
        if len(columns) != len(cells):
            raise ValueError(f"{name}:{number} 模块表列数与表头不符")
        values = dict(zip(columns, cells))
        group = LINK.sub(r"\1", values.get("一级模块", "")).strip(" `")
        if "一级模块" in values and not group:
            raise ValueError(f"{name}:{number} 模块表缺少一级模块")
        child = LINK.sub(r"\1", values.get("二级模块", "")).strip(" `")
        title = (child if child not in ("", "—") else group) if group else LINK.sub(
            r"\1", values["模块"]).strip(" `")
        if not title or not (values.get("功能") or values.get("主要功能") or values.get("主要职责")):
            raise ValueError(f"{name}:{number} 模块表缺少模块名或功能")
        match = re.match(r"^(ARCH-\d+)(?:\s|$)", title)
        layer = LINK.sub(r"\1", values.get("所属层", "")).strip(" `")
        if "所属层" in values and not layer:
            raise ValueError(f"{name}:{number} 模块表缺少所属层")
        parents = (layer, group) if group and child not in ("", "—") else (layer,)
        label = "/".join(part for part in (*parents, title) if part)
        key = match[1] if match else f"{name}#{label}"
        if "协作边界" in values and not values["协作边界"]:
            raise ValueError(f"{name}:{number} 模块表缺少协作边界")
        section = Section(key, label, number, 0, module=True,
                          declares_source=bool({"实现入口", "实现位置"} & set(columns)))
        section.module_path = (*parents, title[match.end():].strip() if match else title)
        section.body.append((number, values["对应需求"]))
        source = values.get("实现入口") or values.get("实现位置")
        if source:
            section.body.append((number, "实现位置 " + source))
        yield section


def sibling_documents(lines):
    """总入口与分册间用同目录文件链接，带锚点的快捷链接只用于页内定位。"""
    for number, raw in lines:
        for link in LINK.finditer(raw):
            url = urlsplit(link[2].strip("<>"))
            name = unquote(url.path).removeprefix("./")
            if (not url.scheme and not url.netloc and not url.fragment
                    and "/" not in name and "\\" not in name and name.endswith(".md")):
                yield number, link[1], name


def requirement_chapters(lines, definitions):
    """标题范围到下一个同级或上级标题为止，重复标题按出现次序加后缀。"""
    chapters = {}
    stack = []
    for number, raw in lines:
        heading = HEADING.match(raw)
        if heading:
            depth = len(heading[1])
            while stack and stack[-1][0] >= depth:
                stack.pop()
            label = LINK.sub(r"\1", heading[2]).strip()
            base = re.sub(r"[^\w\s-]", "", label).replace(" ", "-").casefold()
            slug, suffix = base, 0
            while slug in chapters:
                suffix += 1
                slug = f"{base}-{suffix}"
            chapters[slug] = []
            stack.append((depth, slug))
        keys = definitions.get(number, ())
        for _, slug in stack:
            chapters[slug].extend(keys)
    return chapters


def markdown(path, diagrams=None):
    """跳过代码围栏和注释，保留原文行号。"""
    marker = None
    diagram = None
    comment = False
    for i, line in enumerate(path.read_text(encoding="utf-8-sig").splitlines(), 1):
        if marker:
            match = FENCE.match(line)
            if match and match[1].startswith(marker) and not match[2].strip():
                marker = None
                if diagram is not None:
                    diagrams.append((start, diagram, True))
                    diagram = None
            elif diagram is not None:
                diagram.append((i, line.strip()))
            continue
        if comment:
            if "-->" not in line:
                continue
            line = line.split("-->", 1)[1]
            comment = False
        line = re.sub(r"<!--.*?-->", "", line)
        if "<!--" in line:
            comment = True
            line = line.split("<!--", 1)[0]
        match = FENCE.match(line)
        if match:
            marker = match[1]
            if diagrams is not None and match[2].strip().lower() == "mermaid":
                start, diagram = i, []
        elif not line.startswith(("    ", "\t")) and not line.lstrip().startswith(">"):
            yield i, line
    if diagram is not None:
        diagrams.append((start, diagram, False))


def content(raw):
    heading = HEADING.match(raw)
    return (heading[2] if heading else LIST_PREFIX.sub("", raw)).strip().replace("**", "")


def heading_title(text):
    return re.sub(r"^(?:\d+\.)*\d+[、.]?\s+", "", text.strip("* ")).strip("* ")


PARTIAL_SCOPE = re.compile(
    r"仅(?:适用|引用|限于)|部分适用|共用行|除[^。]*外|"
    r"REQ-\d+\s*(?:中的|中第|的第|的部分)|第\s*[\d一二三四五六七八九十、至]+\s*[行列项]")


def applicable_keys(text):
    """只登记整条引用。后续独立说明中的编号不计入适用范围。"""
    clause, _, rest = LINK.sub(r"\1", text).partition("。")
    if PARTIAL_SCOPE.search(clause) or rest.lstrip().startswith(("仅适用", "仅引用", "仅限于")):
        return []
    return list(dict.fromkeys(key for key in REFERENCE.findall(clause)
                              if key.startswith("REQ-")))


def sections(name, lines):
    """解析编号条款和显式关联需求的普通章节。模块表按行单独处理。"""
    path = Path(name)
    design = is_design(name)
    decision = "decisions" in path.parts or path.stem.upper().startswith("ADR-")
    current = None
    heading = None
    buffered = []
    for number, raw in lines:
        h = HEADING.match(raw)
        level = len(h[1]) if h else 0
        text = content(raw)
        if not h and text.startswith("适用条款"):
            current = None
            continue
        if h:
            heading = (text.replace("\x60", ""), number, level)
            buffered = []
            if current and level <= current.level:
                current = None
        match = DECLARATION.match(text.replace("\x60", ""))
        if match and (h or (not design and not decision) or
                      (design and match[1] == "ARCH") or (decision and match[1] == "ADR")):
            key = match[1] + "-" + match[2]
            current = Section(key, match[3].strip() or key, number,
                              level or (heading[2] if heading else 1))
            yield current
            text = match[3]
        elif (not current and not decision and heading and RELATION.match(text)
              and REFERENCE.search(text)):
            title, start, depth = heading
            current = Section(f"{name}#{title}", title, start, depth, buffered)
            yield current
        if current and text:
            current.body.append((number, text))
        elif heading and not h and text:
            buffered.append((number, text))


def references(section):
    """返回关系种类、目标与来源行。Markdown 链接相对原件，字段路径相对项目根。"""
    for line, text in section.body:
        plain = LINK.sub(r"\1", text)
        for key in REFERENCE.findall(plain):
            if key != section.key:
                yield "id", key, line
        field = PATH_FIELD.match(text)
        for link in LINK.finditer(text):
            destination = link[2].strip("<>")
            if re.match(r"^[A-Za-z]:[\\/]", destination):
                raise ValueError(f"第 {line} 行链接需要项目内相对路径 {destination}")
            url = urlsplit(destination)
            if not url.scheme and not url.netloc and (url.path or url.fragment):
                yield "link", (unquote(url.path), unquote(url.fragment), bool(field)), line
        if field:
            paths = LINK.sub("", field[2]).strip("。")
            for token in re.findall(r"\x60[^\x60]+\x60|[^\s,，、;；]+", paths):
                name = token.strip("\x60")
                if name and "://" not in name and (name != token or "/" in name or Path(name).suffix):
                    yield "source", name, line
