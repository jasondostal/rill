// Compile with the shipping RillSidecar/API.swift. All writes target a
// disposable loopback server, using its temporary bootstrap token on stdin.
import Foundation

@main struct ClientCheck {
    static func main() async throws {
        guard let port = UInt16(CommandLine.arguments.last ?? ""), let token = readLine() else {
            fatalError("Expected local fixture port and disposable token")
        }
        let api = RillClient(host: "http://127.0.0.1:\(port)", token: token)
        guard await api.ping() else { fatalError("Sidecar ping failed") }
        let rows = try await api.listMemories()
        guard let raw = rows.first(where: { $0.memory == "Fixture lantern from the CLI." })
            else { fatalError("Missing CLI note") }
        precondition(raw.canEdit && raw.summary == nil)
        let existing = try JSONDecoder().decode(Memory.self, from: Data(
            #"{"id":"memory:a","summary":"Historical","details":"Detail","kind":"fact"}"#.utf8))
        precondition(existing.text == "Historical" && !existing.canEdit && existing.outcome == nil)
        let resolved = try JSONDecoder().decode(Memory.self, from: Data(
            #"{"id":"memory:b","memory":"Pick a name.","kind":"note","outcome":"Tern"}"#.utf8))
        precondition(resolved.text == "Pick a name." && resolved.outcome == "Tern")
        let review = try JSONDecoder().decode(MemoriesResponse.self, from: Data(
            #"{"findings":[{"kind":"conflict","text":"Two quantities disagree.","scope":"order","sources":["memory:a"],"contrary":["memory:b"]}]}"#.utf8))
        precondition(review.findings?.first?.citations.map(\.label) == ["Source", "Contrary"])
        let weak = try JSONDecoder().decode(MemoriesResponse.self, from: Data(
            #"{"caution":"Check the originals.","memories":[]}"#.utf8))
        precondition(weak.caution == "Check the originals." && weak.findings == nil)
        let search = try await api.recall("Fixture lantern")
        precondition(search.memories.contains { $0.id == raw.id && $0.memory == raw.memory })
        let empty = try await api.recall("Fixture lantern", kind: "identity")
        precondition(empty.memories.isEmpty)
        let saved = try await api.remember("  Sidecar compass.\n", project: "fixture")
        let item = try await api.memoryDetail(saved.memory_id)
        precondition(item.memory == "  Sidecar compass.\n" && item.project == "fixture")
        let full = "Lantern revisions\n" + String(repeating: "🌿 café ", count: 140) + "preserved suffix\n"
        let edit = try await api.editMemory(raw.id, memory: full)
        precondition(edit.memory == full && edit.summary == nil)
        let pin = try await api.setPinned(raw.id, true)
        precondition(pin.pinned == true && pin.memory == full)
        let edited = try await api.recall("preserved suffix", kind: "note", strategy: "literal")
        precondition(edited.memories.first?.memory == full)
        let unpin = try await api.setPinned(raw.id, false)
        precondition(unpin.pinned == false)
        try await api.forget(saved.memory_id)
        let remaining = try await api.listMemories()
        precondition(!remaining.contains { $0.id == saved.memory_id })
        _ = try await api.getSettingsMap()
        print("Sidecar passed. Raw capture, project, search, long correction, pin, forget, settings.")
    }
}
