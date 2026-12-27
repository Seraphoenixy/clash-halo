"""按需求原件核对配置项、功能块和末级条款。"""

from collections import defaultdict
from pathlib import PurePosixPath
import re

from discovery import HEADING, LINK, applicable_keys, content, heading_title, sibling_documents


EXTERNAL_DUTY = re.compile(
    r"(?:用户|人员|所有者|使用者|调用者|开发者|外部设备|备份程序|恢复程序)"
    r"(?:(?!软件|组件|系统|端|工具|Agent)[^。；，]){0,35}?(?:，\s*)?(?:应当|应该|应|必须|须)(?:能)?"
    r"(?:看到|看见|收到|取得|得到|读到|输入|提交|提供|验证|执行|确认|登录|使用|操作|携带)")
DESIGN_REFERENCE = re.compile(
    r"(?:参见|详见|见|依据|按照|依照|参考|遵循)\s*(?:软件|架构|详细|概要)?设计"
    r"|(?:ARCH|ADR)-\d+|(?:design|architecture|SAD|架构设计|详细设计)\.md\b", re.I)
SHALL = re.compile(r"(?<![响对适供反回效感相不“])应(?![用付有对急变许答”])")


def check_requirement_text(raw, where, errors):
    text = raw.replace("**", "").replace("`", "")
    if DESIGN_REFERENCE.search(text) or any(
            re.search(r"设计|架构", link[1]) for link in LINK.finditer(text)):
        errors.append(f"{where} 需求不得反向引用设计或决策")
    duties = re.sub(r"(?:不得|禁止|不应)[^，。；]*人工验收(?:步骤|清单|任务)?", "", text)
    if re.search(r"人工验收(?:步骤|清单|任务)|acceptance\.md|(?:请|要求|安排|须|应)人工验收", duties):
        errors.append(f"{where} 需求不得安排人工验收")
    if re.search(r"应(?:限制为|小于|大于|至少|至多|不超过|不少于)\s*\d", text):
        errors.append(f"{where} 限制和非功能需求用必须")
    if EXTERNAL_DUTY.search(text):
        errors.append(f"{where} 责任主体应为软件或配置项")


def check_clauses(lines, ids, file, errors):
    key = None
    for number, raw in lines:
        text = content(raw)
        if number in ids:
            key = ids[number]
            count = 0
        elif HEADING.match(raw) or text.startswith("适用条款"):
            key = None
        if not key or text.startswith("|"):
            continue
        # 代码字面值和链接目标不参与条款用语判断。
        prose = re.sub(r"\x60[^\x60]*\x60", "", LINK.sub(r"\1", text))
        if re.search(r"(?:软件|端|组件|系统|工具|Agent)\s*将", prose):
            errors.append(f"{file}:{number} {key} 目的声明应与编号条款分开")
        before = count
        count += len(SHALL.findall(prose))
        if before <= 1 < count:
            errors.append(f"{file}:{number} {key} 一条需求只允许一个“应”")


def check_tables(lines, file, errors):
    columns = None
    for number, raw in lines:
        row = raw.strip()
        if not row.startswith("|"):
            columns = None
            continue
        cells = re.split(r"(?<!\\)\|", row.removeprefix("|").removesuffix("|"))
        if columns is None:
            columns = len(cells)
        elif len(cells) != columns:
            errors.append(f"{file}:{number} 表格列数不符，预期 {columns}，实际 {len(cells)}")
        if len(re.findall(r"\b(?:GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+/", cells[0])) > 1:
            errors.append(f"{file}:{number} 同一行包含多个端点，请按方法和路径分行")


def check_outline(catalog, report, expected):
    if any(not name or name.strip() != name for name in expected) or len(set(expected)) != len(expected):
        raise ValueError("--item 需要不重复的非空配置项名称")
    documents = defaultdict(dict)
    for key, item in catalog.records.items():
        if key.startswith("REQ-"):
            documents[item["document"]][int(item["location"].rsplit(":", 1)[1])] = key
    names = []
    pending = []
    errors = report["errors"]
    volumes = {index: {} for index in catalog.requirement_indexes}
    for file, lines in sorted(catalog.outlines.items()):
        ids = documents[file]
        check_clauses(lines, ids, file, errors)
        check_tables(lines, file, errors)
        index = PurePosixPath(file).with_name("requirements.md").as_posix()
        if file in volumes:
            if ids or any(content(raw).startswith("适用条款") for _, raw in lines):
                errors.append(f"{file} 需求总入口中的条款应移至所属配置项分册")
            for number, raw in lines:
                check_requirement_text(raw, f"{file}:{number}", errors)
            continue
        items, opening = inspect_document(file, lines, ids, errors, pending)
        if index in volumes:
            if len(items) != 1:
                errors.append(f"{file} 每份需求分册应包含一个配置项，实际 {len(items)} 章")
            else:
                volumes[index][file] = items[0]
            if not any(target == "requirements.md" for _, _, target in sibling_documents(lines)):
                errors.append(f"{file} 缺少返回需求总入口的链接")
        else:
            check_opening(file, opening, items, errors)
        for name in items:
            if name in names:
                errors.append(f"{file} 配置项重复 {name}")
            names.append(name)
    for index, discovered in volumes.items():
        listed = catalog.requirement_indexes[index]
        opening = " ".join(raw for _, raw in catalog.outlines[index]).replace("**", "")
        check_opening(index, opening, list(discovered.values()), errors)
        for file, name in discovered.items():
            if listed.get(file) != name:
                errors.append(f"{index} 需以配置项名称 {name} 链接到分册 {file}")
        for file in sorted(listed.keys() - discovered.keys()):
            if file not in catalog.missing_documents:
                errors.append(f"{index} 未找到有效的配置项分册 {file}")
    for source, items in (("项目", catalog.items), ("命令行", expected)):
        if items and set(items) != set(names):
            errors.append(f"配置项与{source}确认清单不符，预期 {items}，实际 {names}")
    report["items"] = names
    report["pending"] = sorted(pending)
    report["in_scope"] = report["requirements"] - len(pending)


CATEGORIES = ("功能需求", "非功能需求", "接口需求", "用户需求")


def check_interface_sentences(raw, where, interface, seen, errors):
    """同一配置项内只比较不同接口下的要求句，跳过条款引用。"""
    if raw.startswith(("适用条款", "不适用")):
        return
    text = re.sub(r"^(?:#+\s*|[-*+]\s+)?(?:REQ-\d+\s*)?", "", raw.replace("**", ""))
    for sentence in text.split("。"):
        if not re.search(r"(?<!响)应|必须", sentence):
            continue
        key = re.sub(r"\s+", "", sentence.replace("`", ""))
        previous, location = seen.setdefault(key, (interface, where))
        if previous != interface:
            errors.append(f"{where} {interface}与{location} {previous}重复要求句")


def inspect_document(file, lines, ids, errors, pending):
    intro, names = [], []
    stack = []
    appendix = ""
    category = ""
    interface = group = ""
    categories, non_functional, interfaces, blocks = set(), set(), set(), set()
    sentences = {}

    def close(level):
        while stack and len(stack) >= level - 1:
            label, body = stack.pop()
            if not body:
                errors.append(f"{label} 缺少下级章节或条款")
            if not stack and "功能需求" not in categories:
                errors.append(f"{label} 缺少功能需求")

    def leaf(where, as_heading=False):
        depth = 4 if category in ("功能需求", "接口需求") else 2
        if as_heading and category == "功能需求":
            depth -= 1
        if appendix or len(stack) < depth:
            errors.append(f"{where} 条款应位于功能块的子功能、具体接口或适用的需求类别下")
        elif stack[-1][1] in ("章节", "不适用"):
            errors.append(f"{where} 条款应移至适用的末级子功能或类别")
        else:
            stack[-1][1] = "条款"

    for number, raw in lines:
        where = f"{file}:{number}"
        heading = HEADING.match(raw)
        text = content(raw)
        check_requirement_text(raw, where, errors)
        if (not appendix and category == "接口需求" and len(stack) >= 3
                and (not heading or number in ids)):
            check_interface_sentences(text, where, interface, sentences, errors)
        if number in ids:
            key = ids[number]
            if appendix and "待评估" in appendix:
                pending.append(key)
                continue
            leaf(f"{where} {key}", bool(heading and len(heading[1]) == len(stack) + 2))
            if "调用方" in raw:
                errors.append(f"{where} {key} 应指明外部角色")
            continue
        if not heading:
            if appendix:
                continue
            if not stack:
                intro.append(raw)
            elif text.startswith("适用条款"):
                leaf(where)
                if not applicable_keys(text):
                    errors.append(f"{where} 适用条款需列出完整需求编号，存在差异时在本端独立编写")
            elif (len(stack) >= 2 and category in ("非功能需求", "接口需求", "用户需求")
                  and re.match(r"不适用[。 ，].+", raw)):
                if stack[-1][1]:
                    errors.append(f"{where} 范围与不适用声明冲突")
                stack[-1][1] = "不适用"
            continue
        level = len(heading[1])
        title = heading_title(heading[2])
        if level <= 2:
            close(2)
            appendix = title if title.startswith(("附录", "待确认事项")) else ""
        if level == 1 or appendix:
            continue
        close(level)
        if level != len(stack) + 2:
            errors.append(f"{where} 章节层级跳跃 {title}")
            continue
        if level == 2:
            category = interface = ""
            names.append(title)
            categories.clear()
            non_functional.clear()
            interfaces.clear()
            blocks.clear()
            sentences.clear()
        elif level == 3:
            category = title
            interface = ""
            if title not in CATEGORIES or title in categories:
                errors.append(f"{where} 需求类别无效或重复 {title}")
            categories.add(title)
        elif level == 4:
            if category == "功能需求":
                if title in blocks:
                    errors.append(f"{where} 功能块重复 {title}")
                blocks.add(title)
            elif category == "非功能需求":
                if title in non_functional:
                    errors.append(f"{where} 非功能需求类别重复 {title}")
                non_functional.add(title)
            elif category == "接口需求":
                interface = group = title
                if title in interfaces:
                    errors.append(f"{where} 接口类别重复 {title}")
                interfaces.add(title)
        elif level == 5 and category == "接口需求":
            interface = f"{group} / {title}"
            if interface in interfaces:
                errors.append(f"{where} 具体接口重复 {title}")
            interfaces.add(interface)
        if stack:
            if stack[-1][1] in ("条款", "不适用"):
                errors.append(f"{where} 上级章节已有条款或不适用声明")
            stack[-1][1] = "章节"
        stack.append([f"{where} {title}", ""])
    close(2)
    return names, " ".join(intro).replace("**", "")


def check_opening(file, opening, names, errors):
    count = re.search(r"(\d+)\s*个软件配置项", opening)
    if not names or not count or int(count[1]) != len(names):
        errors.append(f"{file} 开篇应声明软件配置项数量并与分章一致，实际 {len(names)} 章")
    for name in names:
        if name not in opening:
            errors.append(f"{file} 开篇未列出配置项 {name}")
