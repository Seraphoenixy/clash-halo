"""检查工程资料之间的显式关系，提取变更影响范围。"""

from collections import defaultdict
import os
import subprocess

from catalog import CONFIG, kind_of, local


def missing_files(catalog, key):
    item = catalog.records[key]
    paths = [item["document"], *item["source"]]
    return {path for path in paths if not local(catalog.root, path).is_file()}


def inspect(catalog):
    errors = catalog.diagnostics()
    warnings = []
    for name in catalog.instructions:
        if not local(catalog.root, name).is_file():
            errors.append(f"工作约束文件缺失 {name}")

    requirements = {key for key in catalog.records if kind_of(key) == "REQ"}
    designed = set()
    for key, item in catalog.records.items():
        missing = missing_files(catalog, key)
        errors.extend(f"{key} 文件缺失 {name}" for name in sorted(missing))
        kind = kind_of(key)
        if kind == "ARCH":
            linked = requirements.intersection(item["links"])
            if not linked and not catalog.modules.get(key, (None, False))[1]:
                warnings.append(f"{key} 缺少需求关联")
            if key not in catalog.abstract_modules and not item["source"]:
                warnings.append(f"{key} 未登记实现文件")
            designed.update(linked)
    for key in sorted(requirements - designed):
        warnings.append(f"{key} 缺少设计关联")
    if not requirements:
        warnings.append("未找到需求")
    return {"errors": errors, "warnings": warnings, "requirements": len(requirements),
            "with_design": len(designed)}


def changed(root, base):
    def git(*args, optional=False):
        result = subprocess.run(["git", "-C", str(root), *args], capture_output=True)
        if result.returncode and not optional:
            raise ValueError(result.stderr.decode("utf-8", "replace").strip())
        return result.stdout

    def names(*args):
        return {os.fsdecode(s) for s in git(*args).split(b"\0") if s}

    files = names("ls-files", "--others", "--exclude-standard", "-z", "--", ".")
    rev = git("rev-parse", "--verify", "--end-of-options", (base or "HEAD") + "^{commit}",
              optional=base is None).strip()
    if rev:
        files.update(names("diff", "--relative", "--name-only", "--no-renames", "-z",
                           rev.decode("ascii"), "--", "."))
    else:
        files.update(names("ls-files", "--cached", "-z", "--", "."))
    return files


def related_entries(key, links):
    """按直接命中的类型选取关联，避免通过共享模块扩展到其他功能。"""
    kind = kind_of(key)
    neighbors = links[key]
    if kind == "ARCH":
        return neighbors
    # 需求经设计查决策，决策经设计查需求。仅经过直接关联的设计一次。
    target = "ADR" if kind == "REQ" else "REQ"
    return neighbors | {ref for design in neighbors if kind_of(design) == "ARCH"
                        for ref in links[design] if kind_of(ref) == target}


def impact(catalog, ids, paths):
    records = catalog.records
    unknown = set(ids) - records.keys()
    if unknown:
        raise ValueError(f"编号不存在 {sorted(unknown)}")
    links = defaultdict(set)
    direct, matched = set(ids), set()
    for entry in catalog.evidence:
        if entry["field"] == "applicability":
            document = entry["location"].rsplit(":", 1)[0]
            if document in paths:
                matched.add(document)
                direct.add(entry["id"])
    for key, item in records.items():
        for ref in item["links"]:
            links[ref].add(key)
            links[key].add(ref)
        sources = paths.intersection([item["document"], *item["source"]])
        if sources:
            matched.update(sources)
            direct.add(key)
    related = direct.copy()
    for key in direct:
        related.update(related_entries(key, links))
    global_files = paths.intersection([CONFIG, *catalog.instructions])
    selected = sorted(related)
    problems = catalog.diagnostics(related | paths)
    for key in selected:
        problems.extend(f"{key} 文件缺失 {path}" for path in sorted(missing_files(catalog, key)))
    return {"paths": sorted(paths), "direct": sorted(direct),
            "related": sorted(related - direct), "project_rules": sorted(global_files),
            "unmapped": sorted(paths - matched - global_files),
            "locations": {key: records[key]["location"] for key in selected},
            "files": {key: {"source": records[key]["source"]} for key in selected},
            "evidence": [e for e in catalog.evidence if e["id"] in related and
                         (e["field"] != "links" or e["target"] in related)],
            "missing_inputs": problems}
