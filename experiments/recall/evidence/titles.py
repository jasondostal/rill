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
    # Early design records under a former name can't establish which
    # release is current. A dated report may still link the two names.
    if re.search(r"\b(?:version|release|build)\b", task, re.I) and re.search(
        r"\b(?:currently|current|latest|right now|today|is live)\b", task, re.I
    ):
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


def add_naming(prior, via, proposal, *, first=False):
    """Keep direct matches and the filing which justifies using the other name."""
    witness, choices = proposal
    keep = [] if first else prior[:2]
    selected = list(dict.fromkeys([*keep, witness, *choices, *prior]))[:5]
    routes = {
        i: ("possible naming match", witness) for i in choices if i not in keep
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

# A question about the origin of a project often uses its current name,
# while the design decision predates that name. Keep both originals.
_ORIGIN = re.compile(
    r"\b(?:inspir(?:e[ds]?|ation)|motiv(?:ate[ds]?|ation)|prompted|origins?|"
    r"original(?:ly)?|first (?:version|release|plan|design)|"
    r"(?:why|how) .{0,45}\b(?:start(?:ed)?|beg[ai]n|build|create))\b",
    re.I,
)
_INTENT = re.compile(
    r"\b(?:decided to|started (?:as|to|building)|began (?:as|to|building)|"
    r"original (?:plan|goal|purpose)|inspired by|motivated by|to replace)\b",
    re.I,
)
_NEXT_QUESTION = re.compile(
    r"\s+and\s+(?=(?:who|what|when|where|why|how|which|can|should|did|was)\b)", re.I
)


def origin_sources(index, task):
    if not _ORIGIN.search(task) or re.search(_NUMBER, task):
        return None
    matches = [r for r in index.names if re.search(literal(r.name), task)]
    if len(matches) != 1:
        return None
    declaration = matches[0]
    named = index.notes[declaration.source]
    if not named.project:
        return None
    subject = re.compile(literal(declaration.subject), re.I)
    prior = [
        i for i in index.ids[:index.position[named.id]]
        if index.notes[i].project == named.project
        and subject.search(index.notes[i].lead)
    ]
    if len(prior) < 2:
        return None
    basis = [i for i in prior if _INTENT.search(index.notes[i].lead)]
    if not basis:
        return None
    return named.id, basis[:2]


def supports_origin(index, task, hits):
    """An earlier design may predate the name used to test topicality.

    Require the declaration and a relevant design record in the answer.
    A project rename alone cannot substantiate a question about it.
    """
    if not (proposal := origin_sources(index, task)):
        return False
    witness, choices = proposal
    shown = {h.id for h in hits}
    earlier = [i for i in choices if i in shown]
    if witness not in shown or not earlier:
        return False
    item = next(r for r in index.names if r.source == witness)
    expanded = re.sub(literal(item.name), item.subject, task)
    best = max(index.cross(expanded, earlier).values())
    parts = _NEXT_QUESTION.split(expanded)
    if len(parts) != 2 or not _ORIGIN.search(parts[0]):
        return best > 0
    # One filing may explain why a project began while a second states
    # the initial plan. Allow a near-neutral score for a compound query
    # only with a positive match for its origin and support for the rest.
    if best <= -1 or max(index.cross(parts[0], earlier).values()) <= 0:
        return False
    followup = parts[1]
    if item.subject not in followup:
        followup = f"For {item.subject}, {followup}"
    return max(index.cross(followup, [witness, *earlier]).values()) > -1


_ORDINALS = "first second third fourth fifth sixth seventh eighth ninth tenth".split()
_BUILD = re.compile(
    rf"\b(?:({'|'.join(_ORDINALS)}|[1-9][0-9]*(?:st|nd|rd|th))"
    rf"(?:\s+v?{_NUMBER})?\s+build|build\s*#?([1-9][0-9]*))\b",
    re.I,
)


def exact_build(index, task, direct):
    """Bind a stated build number to a matching product and release."""
    builds = _BUILD.findall(task)
    versions = set(re.findall(rf"\bv?({_NUMBER})", task, re.I))
    if len(builds) != 1 or len(versions) != 1:
        return None
    ordinal, numeric = builds[0]
    ordinal = ordinal.casefold()
    if ordinal in _ORDINALS:
        numeric = str(_ORDINALS.index(ordinal) + 1)
    elif ordinal:
        numeric = ordinal[:-2]
    number = versions.pop()
    suffix = re.compile(rf"\s*(?:\({numeric}\)|[,:-]?\s*build\s*#?{numeric}\b)", re.I)
    groups = defaultdict(list)
    for i in direct:
        lead = index.notes[i].lead[:250]
        for match in _VERSION.finditer(lead):
            title, version = match.groups()
            if (
                version == number
                and suffix.match(lead, match.end())
                and title.casefold() not in {"build", "beta", "version", "release"}
                and re.search(literal(title), task, re.I)
            ):
                groups[title.casefold()].append(i)
    if len(groups) != 1:
        return None
    matches = next(iter(groups.values()))
    if any(not same_scope(index, matches[0], i) for i in matches):
        return None
    # Preparation and an on-device observation establish different
    # things from an actual distribution. Prefer a direct distribution
    # report when that is the event being asked about.
    if re.search(r"\b(?:ship(?:ped)?|sent|released?|distributed?|submitted?|review)\b", task, re.I):
        reports = [
            i for i in matches
            if re.search(
                r"\b(?:shipped|went live|was (?:sent|released|distributed|submitted|rejected|approved)|passed review)\b",
                index.notes[i].lead.split(". ", 1)[0], re.I,
            )
        ]
        if reports:
            matches = reports
    if len(matches) == 1:
        return matches[0]
    # Multiple filings can describe exactly that build, e.g. a rollout
    # and an unrelated observation on a test phone. Compare the question
    # to those filings before using the recording date as a tiebreaker.
    scores = index.cross(task, matches)
    return max(matches, key=lambda i: (scores[i], index.position[i]))
