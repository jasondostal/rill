"""Find a dated milestone when a project has changed its public name."""

import re
from collections import defaultdict

from .revisions import _UNCERTAIN
from .terms import tokens
from .titles import literal, same_scope

_STATUS = re.compile(
    r"\b(?:what (?:became of|(?:ever )?happened to)|status (?:of|on)|"
    r"where does .{1,60} stand|(?:the |current )direction (?:of|for)|"
    r"(?:still|an) active project|timeline|did .{1,60}(?:launch|ship|pass review)|"
    r"is .{1,60}released)\b",
    re.I,
)
_SKIP = re.compile(
    r"\b(?:earlier|before|original(?:ly)?|why|borrow|compar\w*|copy|proposed|"
    r"instead|like|for example|versus|vs)\b|\bv?\d+\.\d",
    re.I,
)
_TITLE = re.compile(
    r"""\bas ["“']([A-Z][\w-]{2,})["”']|\b([A-Z][\w-]{2,}) (?:app\b|\(the |project\b|game\b|site\b)"""
)
_ID = re.compile(
    r"""(?:\bbundle(?:\s*(?:id|identifier))?|\bapplication\s*id|--domain-identifier)\b"""
    r"""\s*[:=]?\s*[\x60'"(]*([a-z][a-z0-9-]*(?:\.[a-z][a-z0-9-]*){2,})(?![\w-]|\.[\w-])""",
    re.I | re.ASCII,
)
_RELEASE = re.compile(
    r"\b(?:went live|passed (?:app )?review|was approved|was released|launched|"
    r"shipped|was rejected|(?:was|has been) (?:retired|shelved|cancelled|"
    r"discontinued|withdrawn|shut down))\b",
    re.I,
)
_TRIAL = re.compile(
    r"\b(?:tried|tested|launched|released|shipped|retired) (?:the )?(?:native |new |mobile )?$",
    re.I,
)
_REVIEW = re.compile(r"\b(?:passed (?:app )?review|was approved|was rejected)\b", re.I)
_QUALIFIER = re.compile(
    r"\b(?:rumou?r|pending|false|awaiting|unless|until|denies|unconfirmed)\b", re.I
)


def _opening(note):
    return re.split(r"(?<=[.?!])(?:\s|$)", note.lead[:230])[0]


def _reported(text):
    return "?" not in text and not (_UNCERTAIN.search(text) or _QUALIFIER.search(text))


def _references(index, task, direct):
    """Require an explicit declared name or a recurring label on strong hits."""
    names = defaultdict(list)
    for i in direct[:8]:
        for name in {a or b for a, b in _TITLE.findall(_opening(index.notes[i]))}:
            if tokens(name):
                names[name].append(i)
    declared = {
        n.name: n.source for n in index.names if re.search(literal(n.name), task)
    }
    repeated = {
        n
        for n, ids in names.items()
        if len(ids) >= 2 and set(ids).intersection(direct[:5])
    }
    explicit = declared.keys() | {n for n in repeated if re.search(literal(n), task)}
    if not explicit and re.search(r"(?<!^)(?<![.?!] )\b[A-Z][\w-]{2,}\b", task):
        return None
    titles = explicit or repeated
    if len(titles) != 1:
        return None
    title = next(iter(titles))
    if explicit:
        pattern = re.compile(literal(title))
        refs = [
            i
            for i in direct
            if pattern.search(_opening(index.notes[i]))
            and (title not in declared or same_scope(index, declared[title], i))
        ]
    else:
        refs = names[title]
        # An unnamed task needs a subject word beyond the type of product.
        generic = {
            "status",
            "direction",
            "project",
            "mobile",
            "native",
            "application",
            "game",
            "site",
        }
        query = {
            w.removesuffix("s")
            for w in tokens(task)
            if len(w) >= 4 and w not in generic
        }
        if not any(
            w.removesuffix("s") in query
            for i in refs
            for w in tokens(_opening(index.notes[i]))
        ):
            return None
    if len(refs) < 2 or not all(same_scope(index, refs[0], i) for i in refs):
        return None
    return title, refs


def _one_id(note):
    ids = set(_ID.findall(note.body))
    return next(iter(ids)) if len(ids) == 1 else None


def _predicate(text, end, event, *, identifier=False):
    # Keep the verb on the subject. Skip a version and parenthetical
    # description, but never cross into the next clause or another app.
    hit = event.search(text, end)
    if not hit:
        return False
    gap = text[end : hit.start()].strip()
    if identifier and text[:end].rfind("(") > text[:end].rfind(")"):
        return bool(re.fullmatch(r"(?:,\s*[\w -]+)?\)", gap))
    return bool(
        re.fullmatch(r"(?:app\b\s*)?(?:v?\d+(?:\.\d+)*\s*)?(?:\([^()]*\))?", gap)
    )


def _follow(index, title, refs, event):
    """One exact identifier in the visible view. Both ends must be returned."""
    seeds = {}
    for i in refs:
        note = index.notes[i]
        code = _one_id(note)
        if (
            code
            and code.rpartition(".")[2].casefold() == title.casefold()
            and _reported(_opening(note))
        ):
            seeds[code] = i
    if len(seeds) != 1:
        return {}
    code, seed = next(iter(seeds.items()))
    peers = [n for n in index.notes.values() if code in n.body and _one_id(n) == code]
    if len(peers) > 12:
        return {}
    found = {}
    for note in peers:
        if index.position[note.id] <= index.position[seed]:
            continue
        text = _opening(note)
        key = _ID.search(text)
        if (
            key
            and _reported(text)
            and _predicate(text, key.end(), event, identifier=True)
        ):
            found[note.id] = seed
    return found


def milestones(index, task, direct, shown, via, *, lookup=False):
    """Return a status match, or None to use the regular naming checks."""
    if not shown or not _STATUS.search(task) or _SKIP.search(task):
        return None
    group = _references(index, task, direct)
    if not group:
        return None
    title, refs = group
    name = re.compile(literal(title))
    first = re.search(r"\b(?:first|initial|debut)\b", task, re.I)
    review = re.search(r"\b(?:approv\w*|review|(?:get|got) past)\b", task, re.I)
    event = _REVIEW if review else _RELEASE
    candidates = {}
    for i in refs:
        text = _opening(index.notes[i])
        hit = name.search(text)
        if (
            hit
            and _reported(text)
            and (
                _predicate(text, hit.end(), event)
                or (not first and not review and _TRIAL.search(text[: hit.start()]))
            )
        ):
            candidates[i] = None
    candidates.update(_follow(index, title, refs, event))
    if not candidates:
        return None
    selected = (min if first else max)(candidates, key=index.position.get)
    seed = candidates[selected]
    route = "shared application identifier" if seed else "project milestone"
    keep = [selected, seed] if seed else [selected]
    if not seed and name.search(task):
        # Prefer reports about the requested product to generic release
        # wording shared by unrelated products.
        keep.extend(i for i in refs[:5] if i not in keep)
    ids = list(dict.fromkeys(keep + shown))
    return ids if lookup else ids[:5], via | {selected: (route, seed)}
