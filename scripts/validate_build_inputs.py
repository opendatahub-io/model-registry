#!/usr/bin/env python3
"""Validate dependency and Dockerfile inputs used by the Konflux build simulator."""

from __future__ import annotations

import argparse
import fnmatch
import json
import os
from pathlib import Path
import re
import shlex
import sys
from dataclasses import dataclass, field


@dataclass
class CheckResult:
    checked: int = 0
    errors: list[str] = field(default_factory=list)
    warnings: list[str] = field(default_factory=list)
    details: list[str] = field(default_factory=list)
    summary: str = ""


def parse_requires(text: str) -> list[tuple[str, str]]:
    requires = []
    in_block = False
    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith("require ("):
            in_block = True
            continue
        if in_block and stripped == ")":
            in_block = False
            continue
        if in_block:
            match = re.match(r"^(\S+)\s+(v\S+)", stripped)
            if match:
                requires.append((match.group(1), match.group(2)))
        elif stripped.startswith("require "):
            match = re.match(r"^require\s+(\S+)\s+(v\S+)", stripped)
            if match:
                requires.append((match.group(1), match.group(2)))
    return requires


def parse_replaces(text: str) -> list[tuple[str, str | None, str]]:
    replaces = []
    in_block = False
    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith("replace ("):
            in_block = True
            continue
        if in_block and stripped == ")":
            in_block = False
            continue
        if in_block:
            parts = stripped.split("=>")
            if len(parts) == 2:
                left = parts[0].strip().split()
                if left:
                    replaces.append(
                        (left[0], left[1] if len(left) > 1 else None, parts[1].strip())
                    )
        elif stripped.startswith("replace "):
            parts = stripped.partition("=>")
            if parts[1]:
                left = parts[0].replace("replace", "", 1).strip().split()
                if left:
                    replaces.append(
                        (left[0], left[1] if len(left) > 1 else None, parts[2].strip())
                    )
    return replaces


def replacement_for(
    replaces: list[tuple[str, str | None, str]], module: str, version: str
) -> tuple[str, str | None, str] | None:
    candidates = [
        replace
        for replace in replaces
        if replace[0] == module and replace[1] in (None, version)
    ]
    if not candidates:
        return None
    qualified = [replace for replace in candidates if replace[1] is not None]
    return qualified[-1] if qualified else candidates[-1]


def relative(path: Path, root: Path) -> Path:
    try:
        return path.relative_to(root)
    except ValueError:
        return path


def check_go_modules(root: Path) -> CheckResult:
    root = root.resolve()
    result = CheckResult()

    for gomod in sorted(root.rglob("go.mod")):
        if ".git" in gomod.parts:
            continue
        result.checked += 1
        text = gomod.read_text(encoding="utf-8")
        if not re.search(r"^module\s+(\S+)", text, re.M):
            result.errors.append(
                f"{relative(gomod, root)}: missing module directive"
            )
            continue

        requires = parse_requires(text)
        replaces = parse_replaces(text)
        local_replaces = sorted(
            {
                (old, new)
                for old, _version, new in replaces
                if new.startswith("./") or new.startswith("../")
            }
        )

        external_requires = []
        for module, version in requires:
            replaced = replacement_for(replaces, module, version)
            if replaced is not None:
                _old, _old_version, new = replaced
                if new.startswith("./") or new.startswith("../"):
                    continue
                fields = new.split()
                if len(fields) == 2:
                    module, version = fields
            external_requires.append((module, version))
        external_requires = sorted(set(external_requires))

        gosum = gomod.with_name("go.sum")
        if external_requires:
            if not gosum.exists():
                result.errors.append(
                    f"{relative(gomod, root)}: external requirements but go.sum is missing"
                )
            else:
                sums = gosum.read_text(encoding="utf-8")
                for module, version in external_requires:
                    pattern = re.compile(
                        rf"^{re.escape(module)}\s+{re.escape(version)}\s+h1:", re.M
                    )
                    if not pattern.search(sums):
                        result.errors.append(
                            f"{relative(gomod, root)}: missing go.sum entry for "
                            f"{module} {version}"
                        )

        for old, new in local_replaces:
            target = (gomod.parent / new).resolve()
            try:
                target.relative_to(root)
            except ValueError:
                result.errors.append(
                    f"{relative(gomod, root)}: replace {old} -> {new} "
                    "escapes the repository"
                )
                continue
            if not target.exists():
                result.errors.append(
                    f"{relative(gomod, root)}: replace {old} -> {new} "
                    "does not exist"
                )

        for old, old_version, new in replaces:
            if new.startswith("./") or new.startswith("../"):
                continue
            if new.startswith(("http://", "https://", "git@")):
                qualifier = f" {old_version}" if old_version else ""
                result.warnings.append(
                    f"{relative(gomod, root)}: remote replace {old}{qualifier} -> {new}; "
                    "verify hermetic prefetch can resolve it"
                )

    result.summary = (
        f"Checked {result.checked} go.mod file(s); {len(result.errors)} error(s), "
        f"{len(result.warnings)} warning(s)"
    )
    return result


def check_python_requirements(root: Path) -> CheckResult:
    root = root.resolve()
    requirements = root / "jobs/async-upload/requirements.txt"
    lock = root / "jobs/async-upload/poetry.lock"
    result = CheckResult()

    if not requirements.exists():
        result.errors.append(f"{relative(requirements, root)} is missing")
        result.summary = "Checked 0 pinned Python requirement(s); 1 error(s), 0 warning(s)"
        return result
    if not lock.exists():
        result.errors.append(f"{relative(lock, root)} is missing")

    pins: dict[str, str] = {}
    for number, line in enumerate(
        requirements.read_text(encoding="utf-8").splitlines(), 1
    ):
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        if stripped.startswith(
            ("-e ", "--find-links", "--index-url", "--extra-index-url")
        ):
            result.errors.append(
                f"{relative(requirements, root)}:{number}: unsupported hermetic pip "
                f"option: {stripped}"
            )
            continue
        if stripped.startswith(("git+", "http://", "https://", "file:")) or " @ " in stripped:
            result.errors.append(
                f"{relative(requirements, root)}:{number}: direct/VCS/local reference "
                f"is not hermetic: {stripped}"
            )
            continue

        match = re.match(r"^([A-Za-z0-9_.-]+)==([^ ;]+)(?:\s*;.*)?$", stripped)
        if not match:
            result.errors.append(
                f"{relative(requirements, root)}:{number}: dependency is not exactly "
                f"pinned: {stripped}"
            )
            continue

        name = match.group(1).lower().replace("_", "-")
        version = match.group(2)
        if name in pins and pins[name] != version:
            result.errors.append(
                f"{relative(requirements, root)}:{number}: conflicting pins for {name}: "
                f"{pins[name]} and {version}"
            )
        pins[name] = version

    if lock.exists():
        lock_versions: dict[str, str] = {}
        for block in re.split(
            r"^\[\[package\]\]\s*$", lock.read_text(encoding="utf-8"), flags=re.M
        )[1:]:
            name_match = re.search(r'^name = "([^"]+)"', block, re.M)
            version_match = re.search(r'^version = "([^"]+)"', block, re.M)
            if name_match and version_match:
                lock_versions[name_match.group(1).lower().replace("_", "-")] = (
                    version_match.group(1)
                )

        for name, version in pins.items():
            if name not in lock_versions:
                result.errors.append(
                    f"{relative(requirements, root)}: {name} is not present in poetry.lock"
                )
            elif lock_versions[name] != version:
                result.errors.append(
                    f"{relative(requirements, root)}: {name}=={version} does not match "
                    f"poetry.lock version {lock_versions[name]}"
                )

    result.checked = len(pins)
    result.summary = (
        f"Checked {result.checked} pinned Python requirement(s); "
        f"{len(result.errors)} error(s), {len(result.warnings)} warning(s)"
    )
    return result


def parse_copy_sources(text: str) -> list[str]:
    copies = []
    for line in text.splitlines():
        stripped = line.strip()
        if not stripped.upper().startswith("COPY "):
            continue
        rest = stripped[5:].strip()
        if rest.startswith("--from="):
            continue
        if rest.startswith("["):
            try:
                tokens = json.loads(rest)
            except json.JSONDecodeError:
                tokens = shlex.split(rest)
        else:
            tokens = shlex.split(rest)
        tokens = [token for token in tokens if not token.startswith("--")]
        if len(tokens) >= 2:
            copies.extend(tokens[:-1])
    return copies


def copy_covers(source: str, target: str) -> bool:
    source = os.path.normpath(source)
    target = os.path.normpath(target)
    if source == ".":
        return True
    if source == target:
        return True
    if target.startswith(source.rstrip("/") + "/"):
        return True
    if "*" in source and fnmatch.fnmatch(target, source):
        return True
    return False


def check_dockerfile_copies(root: Path) -> CheckResult:
    root = root.resolve()
    gomod = root / "go.mod"
    dockerfile = root / "Dockerfile"
    result = CheckResult()

    if not gomod.exists() or not dockerfile.exists():
        result.errors.append("root go.mod or Dockerfile is missing")
        result.summary = "Checked 0 local replace target(s); 1 error(s)"
        return result

    local_replaces = [
        (old, new)
        for old, _version, new in parse_replaces(gomod.read_text(encoding="utf-8"))
        if new.startswith("./") or new.startswith("../")
    ]
    copies = parse_copy_sources(dockerfile.read_text(encoding="utf-8"))

    for old, new in local_replaces:
        target = os.path.normpath(new)
        result.checked += 1
        if not any(copy_covers(source, target) for source in copies):
            result.errors.append(
                f"Dockerfile does not COPY local replace target {target} (required by {old})"
            )
        else:
            result.details.append(f"OK: Dockerfile COPY covers local replace target {target}")

    result.summary = (
        f"Checked {result.checked} local replace target(s); {len(result.errors)} error(s)"
    )
    return result


def print_result(result: CheckResult) -> int:
    for warning in result.warnings:
        print(f"WARNING: {warning}")
    for error in result.errors:
        print(f"ERROR: {error}")
    for detail in result.details:
        print(detail)
    print(result.summary)
    return 1 if result.errors else 0


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    subparsers = parser.add_subparsers(dest="command", required=True)

    checks = {
        "go-modules": check_go_modules,
        "python-requirements": check_python_requirements,
        "dockerfile-copies": check_dockerfile_copies,
    }
    for name, check in checks.items():
        subparser = subparsers.add_parser(name)
        subparser.add_argument(
            "--root", type=Path, default=Path("."), help="repository root"
        )
        subparser.set_defaults(check=check)

    args = parser.parse_args()
    return print_result(args.check(args.root))


if __name__ == "__main__":
    sys.exit(main())
