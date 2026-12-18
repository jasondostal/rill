"""Narrow, source-backed search clues from explicit names and releases."""

from collections import defaultdict
from dataclasses import dataclass
import re

import numpy as np

from .terms import tokens


_TITLE = r"[A-Z][A-Za-z0-9-]{2,}(?: [A-Z][A-Za-z0-9-]{1,}){0,2}"
_WORDS = r"[A-Za-z0-9-]+(?: [A-Za-z0-9-]+){0,3}?"
_NAME = rf"(?P<name>{_TITLE})"
_SUBJECT = rf"(?P<old>{_WORDS})"
_PATTERNS = [
    re.compile(pattern)
    for pattern in (
        rf"^{_NAME} \(working name\) is (?:the |[A-Za-z]+['’]s )?{_SUBJECT} app\b",
        rf"^(?:The )?{_SUBJECT} (?:iOS )?app \(working name [\"'“]{_NAME}[\"'”]",
        rf"^(?:[Tt]he )?{_SUBJECT}['’]s working name is {_NAME}(?:[.!,(]|$)",
        rf"^{_NAME} is the working name (?:of|for) (?:the )?{_SUBJECT}(?= [(]|[.!,:]|$)",
        rf"^(?P<old>{_TITLE}) (?:was|has been) renamed (?:to )?{_NAME}(?:[.!,(]|$)",
        rf"^{_NAME} \(formerly (?P<old>{_TITLE})\)",
    )
]
_NUMBER = r"\d+(?:\.\d+)+\b(?!\.\d)"
_VERSION = re.compile(rf"\b({_TITLE}) (?:[vV](?:ersion )?)?({_NUMBER})")


def literal(phrase):
    return rf"(?<![\w-]){re.escape(phrase)}(?![\w-])"


@dataclass(frozen=True)
class Naming:
    name: str
    subject: str
    source: int


def declarations(notes):
    """Rebuild inside the current view. Competing declarations block expansion."""
    names = defaultdict(dict)
    subjects = defaultdict(set)
    for n in notes:
        for expression in _PATTERNS:
            hit = expression.search(n.lead)
            if not hit:
                continue
            name, subject = hit["name"], hit["old"]
            if name.casefold() == subject.casefold() or len(subject) < 4:
                continue
            if len(subject.split()) == 1 and not subject[0].isupper():
                continue
            names[name.casefold()][subject.casefold()] = Naming(name, subject, n.id)
            subjects[subject.casefold()].add(name.casefold())
            break
    return [
        entry
        for candidates in names.values()
        if len(candidates) == 1
        for key, entry in candidates.items()
        if len(subjects[key]) == 1
    ]


def same_scope(index, source, candidate):
    left, right = index.notes[source].project, index.notes[candidate].project
    if not left or not right:
        return True

    def normalized(label):
        return re.sub(r"[-_.\s]+", " ", label.casefold()).strip()

    return bool(normalized(left)) and normalized(left) == normalized(right)


def former_subject(index, task, *, require=None):
    if len(tokens(task)) <= 1 or re.search(_NUMBER, task):
        return None
    matches = [r for r in index.names if re.search(literal(r.name), task)]
    if len(matches) != 1:
        return None
    item = matches[0]
    old = re.compile(literal(item.subject), re.I)
    # Require corroboration before the name change. Avoid projecting later
    # reuses or a similarly named project back into the old history.
    earlier = [
        i
        for i in index.ids[: index.position[item.source]]
        if same_scope(index, item.source, i)
    ]
    exact = {i for i in earlier if old.search(index.notes[i].body)}
    if len(exact) < 2 or (require is not None and require not in exact):
        return None

    expanded = re.sub(literal(item.name), item.subject, task)
    raw = index.features(expanded)["raw"]
    top = np.argsort(-raw, kind="stable")[:5]
    if not any(index.ids[j] in exact for j in top):
        return None

    # The last word of an explicit description may be abbreviated.
    # A longer spelling is weaker evidence, so it needs its own score.
    eligible = exact.copy()
    stem, _, suffix = item.subject.rpartition(" ")
    if len(stem) >= 6 and suffix.isupper() and 2 <= len(suffix) <= 3:
        variant = re.compile(
            literal(stem) + r" " + re.escape(suffix) + r"[a-z]{3,}\b", re.I
        )
        eligible.update(i for i in earlier if variant.search(index.notes[i].lead))
    candidates = sorted(
        eligible, key=lambda i: (-raw[index.position[i]], index.position[i])
    )[:6]
    score = index.cross(expanded, candidates)
    if max(score.values()) < 0:
        return None
    choices = [
        i
        for i in sorted(candidates, key=score.get, reverse=True)
        if i in exact or score[i] >= 0
    ]
    return item.source, choices[:2]


def add_naming(prior, via, proposal):
    """Keep direct matches and the filing which justifies using the other name."""
    witness, choices = proposal
    selected = list(dict.fromkeys([*prior[:2], witness, *choices, *prior]))[:5]
    routes = {
        i: ("possible naming match", witness) for i in choices if i not in prior[:2]
    }
    return selected, via | routes | {witness: ("naming source", None)}


def named_release(index, task, direct, shown, via, *, lookup=False):
    """Require a complete title and one exact dotted number in either order."""
    versions = set(re.findall(rf"\b[vV]?({_NUMBER})", task))
    if len(versions) != 1:
        return shown, via
    groups = defaultdict(list)
    for i in direct:
        for title, number in _VERSION.findall(index.notes[i].lead[:180]):
            if title.casefold() in {"version", "release", "public", "build", "beta"}:
                continue
            if number in versions and re.search(literal(title), task, re.I):
                groups[title.casefold()].append(i)
    if len(groups) != 1:
        return shown, via
    matches = list(dict.fromkeys(next(iter(groups.values()))))
    visible = shown[:3] if lookup else shown
    if len(matches) < 2 or len(set(matches) & set(visible)) >= 2:
        return shown, via
    first = matches[0]
    latest = max(matches, key=index.position.get)
    if not same_scope(index, first, latest):
        return shown, via
    keep = shown[:1] if lookup else shown[:2]
    selected = list(dict.fromkeys(keep + [first, latest] + shown))
    if not lookup:
        selected = selected[:5]
    return selected, via | {
        i: ("matching title and version", None)
        for i in (first, latest)
        if i not in keep
    }
