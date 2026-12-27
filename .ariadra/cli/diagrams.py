"""比对标记的 Mermaid 模块图与职责表。其他图由项目的 Mermaid 渲染器验证。"""

from collections import Counter
import re

from discovery import is_design, markdown

ROLES = ("overview", "decomposition", "collaboration")
TAG = re.compile(r"%%\s*ariadra:(\S+)")
NODE = r'([A-Za-z][A-Za-z0-9_]*)(?:\["([^"\n]+)"\])?'
EDGE = re.compile(NODE + r"\s*-->\s*(?:\|([^|]+)\|\s*)?" + NODE)
FLOW_NODE = re.compile(
    r'([A-Za-z][A-Za-z0-9_]*)(?:\["([^"]+)"\]|\("([^"]+)"\)|\[\("([^"]+)"\)\])?'
)
FLOW_EDGE = re.compile(r"(.+?)\s*-->\s*\|([^|]+)\|\s*(.+)")
MEMBER = re.compile(r'(subgraph\s+)?([A-Za-z][A-Za-z0-9_]*)\s*\["([^"]+)"\]')
SPACING = re.compile(r"([A-Za-z][A-Za-z0-9_]*)\s*~~~\s*([A-Za-z][A-Za-z0-9_]*)")


def grouped_overview(file, lines):
    """分组定义所属层，组内节点定义一级模块。不可见连线只参与排版。"""
    nodes, edges, owners = {}, [], {}
    group = None
    for n, line in lines:
        loc = f"{file}:{n}"
        if line == "end":
            if not group:
                raise ValueError(f"{loc} 分层图缺少对应的分组")
            if not edges or edges[-1][0] != group:
                raise ValueError(f"{loc} 分层图存在空分组 {group}")
            group = None
            continue
        if group and re.fullmatch(r"direction\s+(?:TB|TD|BT|LR|RL)", line):
            continue
        if spacing := SPACING.fullmatch(line):
            left, right = spacing.groups()
            if left == right or any(k not in owners or owners[k] != group for k in (left, right)):
                raise ValueError(f"{loc} 排版连线须连接同组的两个已定义节点")
            continue
        match = MEMBER.fullmatch(line)
        if not match:
            raise ValueError(f"{loc} 分层图需逐行声明所属层和一级模块")
        opening, key, label = match.groups()
        if not label.strip() or key == "System" or key in nodes:
            raise ValueError(f"{loc} 节点重复、名称为空或标识无效 {key}")
        if opening and group:
            raise ValueError(f"{loc} 分层图的所属层不能嵌套")
        if not opening and not group:
            raise ValueError(f"{loc} 分层图的一级模块须直接位于所属层内")
        nodes[key] = (label, loc)
        owners[key] = group
        if opening:
            group = key
        else:
            edges.append((group, key, loc))
    if group:
        raise ValueError(f"{nodes[group][1]} 分层图分组未关闭 {group}")
    return "overview", nodes, edges


def read_dataflow(file, start, lines):
    """矩形代表职责表中的模块，圆角框和圆柱分别代表外部参与者和存储。"""
    nodes, modules, edges = {}, {}, []
    for n, line in lines:
        loc = f"{file}:{n}"
        match = FLOW_EDGE.fullmatch(line)
        if not match or not match[2].strip():
            raise ValueError(f"{loc} 数据流图每行需写一条标注数据内容的有向边")
        ends = []
        for token in (match[1], match[3]):
            node = FLOW_NODE.fullmatch(token)
            if not node:
                raise ValueError(f"{loc} 数据流节点格式无效 {token}")
            key, module, actor, store = node.groups()
            ends.append(key)
            label = module or actor or store
            if not label:
                if key not in nodes:
                    raise ValueError(f"{loc} 数据流图未定义节点 {key}")
                continue
            if not label.strip() or nodes.setdefault(key, node.groups()) != node.groups():
                raise ValueError(f"{loc} 数据流节点 {key} 名称为空或声明不一致")
            if module:
                modules.setdefault(key, (module, loc))
            elif label.strip().endswith("模块"):
                raise ValueError(f"{loc} 数据流图的模块必须使用矩形 {key}")
        left, right = ends
        if left == right:
            raise ValueError(f"{loc} 数据流不能指向同一节点 {left}")
        if not any(key in modules for key in ends) and not (
            (nodes[left][2] and nodes[right][3]) or (nodes[left][3] and nodes[right][2])
        ):
            raise ValueError(f"{loc} 非模块间只允许外部参与者读写存储")
        edges.append((left, right, loc))
    if not modules:
        raise ValueError(f"{file}:{start} 数据流图缺少模块")
    return "dataflow", modules, edges


def read_graph(file, start, lines, closed):
    tags = [(n, m[1]) for n, line in lines if (m := TAG.fullmatch(line))]
    if not tags:
        return
    where = f"{file}:{start}"
    if len(tags) != 1 or tags[0][1] not in (*ROLES, "dataflow"):
        raise ValueError(f"{where} 模块图标记重复或无效")
    if not closed:
        raise ValueError(f"{where} 模块图围栏未关闭")
    role = tags[0][1]
    body = [(n, line) for n, line in lines if line and not line.startswith("%%")]
    if not body or not re.fullmatch(r"flowchart\s+(?:TB|TD|BT|LR|RL)", body[0][1]):
        raise ValueError(f"{where} 模块图需声明 flowchart 方向")
    if role == "dataflow":
        return read_dataflow(file, start, body[1:])
    if role == "overview" and any(re.match(r"subgraph\s", line) for _, line in body[1:]):
        return grouped_overview(file, body[1:])
    nodes, edges = {}, []
    for n, line in body[1:]:
        loc = f"{file}:{n}"
        match = EDGE.fullmatch(line)
        if not match:
            raise ValueError(f"{loc} 模块图每行需写一条有向边")
        left, source, action, right, target = match.groups()
        if left == right:
            raise ValueError(f"{loc} 模块不能指向自身 {left}")
        if role == "collaboration" and not (action or "").strip():
            raise ValueError(f"{loc} 协作图缺少交接内容")
        if role != "collaboration" and action is not None:
            raise ValueError(f"{loc} 分解图只表示组成关系")
        for key, label in ((left, source), (right, target)):
            if label is None:
                if key not in nodes:
                    raise ValueError(f"{loc} 未定义节点 {key}，首次使用需标明名称")
            elif not label.strip() or (key in nodes and nodes[key][0] != label):
                raise ValueError(f"{loc} 节点 {key} 名称为空或不一致")
            else:
                nodes.setdefault(key, (label, loc))
        edges.append((left, right, loc))
    if not edges:
        raise ValueError(f"{where} 空模块图")
    return role, nodes, edges


def paths(nodes, edges):
    """每个分解节点只能有一个上级。路径包含层、一级模块和可选的二级模块。"""
    parents = {}
    for left, right, loc in edges:
        if right in parents:
            raise ValueError(f"{loc} 重复归属 {nodes[right][0]}")
        parents[right] = left
    branches = set(parents.values())
    for key, (_, loc) in nodes.items():
        if key == "System" and (key in parents or key not in branches):
            raise ValueError(f"{loc} System 只能作为系统根节点")
        chain = []
        cursor = key
        while True:
            if cursor in chain:
                raise ValueError(f"{loc} 分解关系成环 {cursor}")
            chain.append(cursor)
            if cursor not in parents:
                break
            cursor = parents[cursor]
        # 总览可将所有层置于同一个系统根节点下。
        if chain[-1] == "System":
            chain.pop()
        if chain:
            yield key, tuple(nodes[i][0] for i in reversed(chain)), loc, key not in branches


def check_diagrams(catalog, errors, required):
    counts = Counter()
    graphs = []
    for file in sorted(catalog.documents):
        if not is_design(file):
            continue
        blocks = []
        list(markdown(catalog.root / file, blocks))
        for block in blocks:
            try:
                graph = read_graph(file, *block)
                if graph:
                    counts[graph[0]] += 1
                    graphs.append(graph)
            except ValueError as error:
                errors.append(str(error))
    if required:
        for role in ROLES:
            if not counts[role]:
                errors.append(f"{next(iter(catalog.modules.values()), ('设计资料',))[0]} 缺少模块图 ariadra:{role}")
    if not graphs:
        return dict(counts)

    expected = {}
    for key, path in catalog.module_paths.items():
        loc = catalog.modules[key][0]
        if not all(path) or path in expected:
            errors.append(f"{loc} 职责表模块路径缺项或重复 {' / '.join(path)}")
        expected[path] = loc
    top = {path[:2]: loc for path, loc in expected.items()}
    registered, identifiers, names = {}, {}, {}
    for role, wanted in (("overview", top), ("decomposition", expected)):
        if not counts[role] and (role == "overview" or not any(counts[k] for k in ROLES)):
            continue
        shown = set()
        for kind, nodes, edges in graphs:
            if kind != role:
                continue
            try:
                for key, path, loc, leaf in paths(nodes, edges):
                    if identifiers.setdefault(key, path) != path:
                        errors.append(f"{loc} 节点 {key} 的名称或层级不一致")
                    if names.setdefault(path, key) != key:
                        errors.append(f"{loc} 同一模块 {' / '.join(path)} 使用了不同节点标识")
                    if not leaf:
                        continue
                    title = " / ".join(path)
                    if path in shown:
                        errors.append(f"{loc} 重复分解 {title}")
                    if path not in wanted:
                        errors.append(f"{loc} 职责表中没有此归属 {title}")
                    shown.add(path)
                    if kind == "decomposition":
                        registered[key] = path
            except ValueError as error:
                errors.append(str(error))
        for missing in sorted(wanted.keys() - shown):
            errors.append(f"{wanted[missing]} {role} 遗漏 {' / '.join(missing)}")

    leaf_names = Counter(path[-1] for path in expected if path)
    for role, nodes, _ in graphs:
        if role == "dataflow":
            for key, (label, loc) in nodes.items():
                if not label.endswith("模块") or not leaf_names[label]:
                    errors.append(f"{loc} 数据流图未使用职责表的末级模块全称 {key} {label}")
                elif counts["decomposition"]:
                    if key not in registered or registered[key][-1] != label:
                        errors.append(f"{loc} 数据流模块与分解图的标识或名称不一致 {key} {label}")
                elif leaf_names[label] != 1:
                    errors.append(f"{loc} 数据流模块同名，需用分解图明确归属 {label}")
            continue
        if role != "collaboration":
            continue
        for key, (label, loc) in nodes.items():
            if key not in registered:
                errors.append(f"{loc} 协作图引用未定义模块 {key} {label}")
            elif registered[key][-1] != label:
                errors.append(f"{loc} 协作模块 {key} 名称不一致，预期 {registered[key][-1]}，实际 {label}")
    return dict(counts)
