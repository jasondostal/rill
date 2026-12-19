// Store.swift — observable app state. Owns config, data, capture draft, undo.

import SwiftUI
import Combine
import ServiceManagement

/// Lightweight breadcrumb log to /tmp so runtime state is observable without a UI
/// screenshot. Harmless to keep; useful when iterating on a menu-bar app.
enum SidecarLog {
	static let path = "/tmp/rill-sidecar.log"
	static func write(_ msg: String) {
		NSLog("[rill-sidecar] %@", msg)   // -> unified log (log show ... process RillSidecar)
		let line = "\(Date()) \(msg)\n"
		guard let data = line.data(using: .utf8) else { return }
		if !FileManager.default.fileExists(atPath: path) {
			_ = FileManager.default.createFile(atPath: path, contents: nil)
		}
		if let fh = FileHandle(forWritingAtPath: path) {
			fh.seekToEndOfFile(); fh.write(data); try? fh.close()
		}
	}
}

@MainActor
final class AppState: ObservableObject {
	enum Pane { case home, search, settings }

	// Routing
	@Published var pane: Pane = .home

	// Config
	@Published var host: String { didSet { UserDefaults.standard.set(host, forKey: "rill.host") } }
	@Published var token: String { didSet { UserDefaults.standard.set(token, forKey: "rill.token") } }
	@Published var defaultProject: String { didSet {
		UserDefaults.standard.set(defaultProject, forKey: "rill.defaultProject")
		if defaultProject != oldValue { scheduleCapturePush() }
	} }

	// Launch at login (SMAppService, macOS 13+).
	@Published var launchAtLogin: Bool = (SMAppService.mainApp.status == .enabled)
	func setLaunchAtLogin(_ on: Bool) {
		do {
			if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
			launchAtLogin = (SMAppService.mainApp.status == .enabled)
			SidecarLog.write("launchAtLogin -> \(launchAtLogin)")
		} catch {
			errorMessage = "Launch-at-login: \(error.localizedDescription)"
			launchAtLogin = (SMAppService.mainApp.status == .enabled)
		}
	}

	// Data
	@Published var memories: [Memory] = []
	@Published var loading = false
	@Published var connected = false
	@Published var errorMessage: String?
	@Published var memCount: Int = 0

	// Capture draft
	@Published var saving = false
	@Published var captureError: String?
	@Published var draftText: String = ""
	@Published var freshID: String? = nil   // row to flash after save

	// Search
	@Published var searchQuery: String = ""
	@Published var searchKind: String? = nil
	@Published var strategy = "auto"
	@Published var searchError: String?
	@Published var searchCaution: String?
	@Published var searchFindings: [SearchFinding] = []
	private var searchRevision = 0
	@Published var searchResults: [Memory] = []
	@Published var searchEntities: [EntityLite] = []
	@Published var searching = false

	// Undo (deferred delete: server forget only fires after the window elapses)
	@Published var undo: UndoEntry? = nil
	private var undoTask: Task<Void, Never>? = nil
	struct UndoEntry: Equatable { let memory: Memory; let index: Int?; let searchIndex: Int?; let query: String }
	private var pendingDeletes = Set<String>()

	let theme: ThemeManager

	var client: RillClient { RillClient(host: host, token: token) }
	var isConfigured: Bool { !host.isEmpty && !token.isEmpty }

	init() {
		let d = UserDefaults.standard
		host = d.string(forKey: "rill.host") ?? "https://rill.example.com"
		// Token lives in the app prefs domain (seeded from .env by build.sh). Same
		// at-rest exposure as the .env it came from; no Keychain ACL prompts, no
		// blocking SecItem call on the launch path.
		token = d.string(forKey: "rill.token") ?? ""
		defaultProject = d.string(forKey: "rill.defaultProject") ?? ""
		theme = ThemeManager(Self.loadTheme())
	}

	// MARK: - Theme persistence

	private static func loadTheme() -> ThemeKnobs {
		if let data = UserDefaults.standard.data(forKey: "rill.theme"),
		   let k = try? JSONDecoder().decode(ThemeKnobs.self, from: data) { return k }
		return .presets[0]
	}

	private func saveThemeLocal() {
		if let data = try? JSONEncoder().encode(theme.knobs) {
			UserDefaults.standard.set(data, forKey: "rill.theme")
		}
	}

	// Called from the settings UI on every theme tweak: persist locally now,
	// push to the server (debounced) so the theme follows the user cross-device.
	func persistTheme() {
		saveThemeLocal()
		scheduleThemePush()
	}

	private var themePushTask: Task<Void, Never>? = nil
	private func scheduleThemePush() {
		themePushTask?.cancel()
		themePushTask = Task { [weak self] in
			try? await Task.sleep(nanoseconds: 700_000_000)
			guard !Task.isCancelled else { return }
			await self?.pushTheme()
		}
	}

	private func pushTheme() async {
		guard isConfigured,
		      let data = try? JSONEncoder().encode(theme.knobs),
		      let json = String(data: data, encoding: .utf8) else { return }
		do { try await client.updateSetting("appearance.theme", json); SidecarLog.write("theme: pushed to server") }
		catch { SidecarLog.write("theme: push failed (needs admin token?) — \(error.localizedDescription)") }
	}

	private var capturePushTask: Task<Void, Never>? = nil
	private func scheduleCapturePush() {
		capturePushTask?.cancel()
		capturePushTask = Task { [weak self] in
			try? await Task.sleep(nanoseconds: 700_000_000)
			guard !Task.isCancelled else { return }
			guard let self, self.isConfigured else { return }
			try? await self.client.updateSetting("capture.default_project", self.defaultProject)
			SidecarLog.write("capture defaults pushed")
		}
	}

	// Pull theme + capture defaults from the server (one GET). Applies without
	// re-pushing, so there's no feedback loop.
	func syncSettingsFromServer() async {
		guard isConfigured else { return }
		guard let map = try? await client.getSettingsMap() else { return }
		if let v = map["appearance.theme"], let data = v.data(using: .utf8),
		   let knobs = try? JSONDecoder().decode(ThemeKnobs.self, from: data), knobs != theme.knobs {
			theme.knobs = knobs
			saveThemeLocal()
			SidecarLog.write("theme: synced from server (\(knobs.name))")
		}
		if let p = map["capture.default_project"], p != defaultProject {
			defaultProjectSilently(p)
		}
	}

	// Apply server-sourced capture defaults without triggering a push-back.
	private func defaultProjectSilently(_ p: String) {
		capturePushTask?.cancel()
		UserDefaults.standard.set(p, forKey: "rill.defaultProject")
		defaultProject = p; capturePushTask?.cancel()
	}

	// MARK: - Loading

	func refresh() async {
		guard isConfigured else { connected = false; SidecarLog.write("refresh: not configured (host/token empty)"); return }
		loading = true; errorMessage = nil
		do {
			let loaded = try await client.listMemories(limit: 50)
			memories = loaded.filter { !pendingDeletes.contains($0.id) }
			memCount = memories.count
			connected = true
			await syncSettingsFromServer()
		} catch {
			errorMessage = error.localizedDescription
			connected = false
			SidecarLog.write("refresh: FAILED — \(error.localizedDescription)")
		}
		loading = false
	}

	func testConnection() async -> Bool {
		let ok = await client.ping()
		connected = ok
		if ok { await refresh() }
		return ok
	}

	// MARK: - Capture

	func save() async {
		let text = draftText
		guard !saving, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return }
		saving = true
		captureError = nil
		defer { saving = false }
		do {
			let project = defaultProject.trimmingCharacters(in: .whitespacesAndNewlines)
			let res = try await client.remember(text, project: project)
			invalidateFindings()
			if draftText == text { draftText = "" }
			await refresh()
			freshID = res.memory_id
			Task { try? await Task.sleep(nanoseconds: 600_000_000); if freshID == res.memory_id { freshID = nil } }
		} catch { captureError = error.localizedDescription }
	}

	// Update both lists from the returned record, including the pin status
	// omitted from recall hits. A search can reach outside the recent list.
	private func apply(_ row: Memory) {
		if let i = memories.firstIndex(where: { $0.id == row.id }) { memories[i] = row }
		if let i = searchResults.firstIndex(where: { $0.id == row.id }) { searchResults[i] = row }
	}

	func togglePin(_ row: Memory) async {
		do {
			let current: Memory
			if let known = memory(byID: row.id), known.pinned != nil { current = known }
			else { current = try await client.memoryDetail(row.id) }
			apply(try await client.setPinned(row.id, current.pinned != true))
			invalidateFindings()
		} catch { errorMessage = error.localizedDescription }
	}

	// A review can depend on uncited notes. Any local mutation can
	// invalidate a result, including one still in flight.
	private func invalidateFindings() {
		searchRevision += 1
		searching = false
		searchFindings = []
		searchCaution = nil
	}

	func forget(_ m: Memory) {
		guard pendingDeletes.insert(m.id).inserted else { return }
		invalidateFindings()
		undoTask?.cancel()
		if let prior = undo { Task { await commitForget(prior) } }
		let entry = UndoEntry(memory: m, index: memories.firstIndex { $0.id == m.id },
		                      searchIndex: searchResults.firstIndex { $0.id == m.id }, query: searchQuery)
		memories.removeAll { $0.id == m.id }
		searchResults.removeAll { $0.id == m.id }
		undo = entry
		undoTask = Task { [weak self] in
			try? await Task.sleep(nanoseconds: 5_000_000_000)
			guard !Task.isCancelled else { return }
			await self?.commitForget(entry)
		}
	}

	private func commitForget(_ entry: UndoEntry) async {
		if undo == entry { undo = nil }
		do {
			try await client.forget(entry.memory.id)
			pendingDeletes.remove(entry.memory.id)
		} catch {
			restore(entry)
			errorMessage = error.localizedDescription
		}
	}

	private func restore(_ entry: UndoEntry) {
		pendingDeletes.remove(entry.memory.id)
		if let i = entry.index { memories.insert(entry.memory, at: min(i, memories.count)) }
		if let i = entry.searchIndex, entry.query == searchQuery {
			searchResults.insert(entry.memory, at: min(i, searchResults.count))
		}
	}

	func restoreUndo() {
		guard let entry = undo else { return }
		undoTask?.cancel()
		restore(entry)
		undo = nil
	}

	func runSearch() async {
		searchRevision += 1
		let revision = searchRevision
		let q = searchQuery
		searchError = nil
		searchCaution = nil
		searchFindings = []
		searchResults = []
		searchEntities = []
		searching = !q.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
		guard searching else { return }
		defer { if revision == searchRevision { searching = false } }
		do {
			let r = try await client.recall(q, kind: searchKind, strategy: strategy)
			guard revision == searchRevision, q == searchQuery, !Task.isCancelled else { return }
			searchResults = r.memories.filter { !pendingDeletes.contains($0.id) }
			searchEntities = r.entities
			searchCaution = r.caution
			if pendingDeletes.isEmpty { searchFindings = r.findings }
		} catch {
			if revision == searchRevision && !Task.isCancelled { searchError = error.localizedDescription }
		}
	}

	func loadDetail(_ id: String) async throws -> Memory {
		let row = try await client.memoryDetail(id)
		apply(row)
		return row
	}

	func memory(byID id: String) -> Memory? {
		memories.first { $0.id == id } ?? searchResults.first { $0.id == id }
	}

	func saveEdit(_ id: String, text: String) async throws -> Memory {
		let row = try await client.editMemory(id, memory: text)
		invalidateFindings()
		apply(row)
		return row
	}
}

// Relative time: "3m", "2h", "5d", or ISO date.
func relativeTime(_ iso: String?) -> String {
	guard let iso, let date = isoDate(iso) else { return "" }
	let s = Int(Date().timeIntervalSince(date))
	if s < 60 { return "\(max(0, s))s" }
	if s < 3600 { return "\(s / 60)m" }
	if s < 86400 { return "\(s / 3600)h" }
	if s < 86400 * 7 { return "\(s / 86400)d" }
	return String(iso.prefix(10))
}

private let isoFormatters: [ISO8601DateFormatter] = {
	let a = ISO8601DateFormatter(); a.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
	let b = ISO8601DateFormatter(); b.formatOptions = [.withInternetDateTime]
	return [a, b]
}()

private func isoDate(_ s: String) -> Date? {
	for f in isoFormatters { if let d = f.date(from: s) { return d } }
	return nil
}
