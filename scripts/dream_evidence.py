"""Discovery inputs and citation mapping shared by local and remote agents."""

from pathlib import Path


PROMPT = (Path(__file__).resolve().parents[1] / "internal/memory/discovery.txt").read_text()
KINDS = ["report", "pattern", "relationship", "change", "correction", "conflict"]
ROLES = ("sources", "earlier", "exceptions", "contrary")


def task(packet):
    # Keep record IDs, credentials, caller metadata and the manifest local.
    fields = ("memory", "created_at", "updated_at", "open", "due_at", "outcome")
    notes = {f"n{i}": {k: note[k] for k in fields if k in note}
             for i, note in enumerate(packet["notes"], 1)}
    if not notes:
        raise ValueError("no notes to send")
    # Group self-reported writers locally. The writer may be different
    # from the speaker or the person whose choices a note describes.
    writers = {}
    for entry, note in zip(notes.values(), packet["notes"], strict=True):
        if note.get("author"):
            entry["writer"] = writers.setdefault(note["author"], f"w{len(writers) + 1}")
    # A cross-project replay needs the grouping, without disclosing names.
    if len(packet.get("projects", [])) > 1:
        projects = {}
        for entry, note in zip(notes.values(), packet["notes"], strict=True):
            if note.get("project"):
                entry["project"] = projects.setdefault(note["project"], f"p{len(projects) + 1}")
    evidence = {"sections": packet["sections"], "notes": notes}
    citations = {"type": "array", "items": {"type": "string", "enum": list(notes)}}
    finding = {
        "type": "object", "additionalProperties": False,
        "required": ["section", "kind", "scope", "text", *ROLES],
        "properties": {
            "section": {"type": "string", "enum": packet["sections"]},
            "kind": {"type": "string", "enum": KINDS},
            "scope": {"type": "string"}, "text": {"type": "string"},
            **{role: citations for role in ROLES},
        },
    }
    schema = {
        "type": "object", "additionalProperties": False, "required": ["findings"],
        "properties": {"findings": {"type": "array", "items": finding}},
    }
    return evidence, schema


def restore_citations(packet, findings):
    ids = {f"n{i}": note["id"] for i, note in enumerate(packet["notes"], 1)}
    for finding in findings:
        for field in ROLES:
            finding[field] = [ids[label] for label in finding[field]]
    return findings
