// API.swift — direct REST client for a running Rill server. Native URLSession,
// so no CORS and no proxy: the popover talks straight to rill.example.com with a
// Bearer PAT. Field names mirror internal/memory/*.go json tags exactly.

import Foundation

// MARK: - Wire models

#if canImport(FoundationNetworking)
import FoundationNetworking
#endif

/// Notes carry their complete wording in memory. Existing structured records
/// have a summary and optional details. The API only revises text on notes.
struct Memory: Identifiable, Decodable, Equatable {
	let id: String
	let memory: String?
	let summary: String?
	let details: String?
	let outcome: String?
	let kind: String
	let author: String?
	let project: String?
	let pinned: Bool?
	let createdAt: String?
	let mentionedEntities: [EntityLite]?

	var text: String { memory ?? summary ?? "" }
	var canEdit: Bool { memory != nil && kind == "note" }

	enum CodingKeys: String, CodingKey {
		case id, memory, summary, details, outcome, kind, author, project, pinned
		case createdAt = "created_at"
		case mentionedEntities = "mentioned_entities"
	}
}

struct EntityLite: Identifiable, Codable, Equatable, Hashable {
	let id: String
	let name: String
	let type: String
	var mentionCount: Int?
	enum CodingKeys: String, CodingKey { case id, name, type, mentionCount = "mention_count" }
}

struct SearchFinding: Decodable {
	let text: String
	let kind: String
	let scope: String
	let historical: Bool?
	let sources: [String]?
	let earlier: [String]?
	let exceptions: [String]?
	let contrary: [String]?
	let newerEvidence: [String]?

	enum CodingKeys: String, CodingKey {
		case text, kind, scope, historical, sources, earlier, exceptions, contrary
		case newerEvidence = "newer_evidence"
	}

	struct Citation: Identifiable {
		let id: String
		let label: String
	}

	var citations: [Citation] {
		let groups = [("Later note", newerEvidence), ("Source", sources), ("Contrary", contrary),
		              ("Exception", exceptions), ("Earlier", earlier)]
		var seen = Set<String>()
		var rows: [Citation] = []
		for (label, ids) in groups {
			for id in ids ?? [] where seen.insert(id).inserted {
				rows.append(Citation(id: id, label: label))
			}
		}
		return rows
	}
}

struct MemoriesResponse: Decodable {
	let caution: String?
	let findings: [SearchFinding]?
	let memories: [Memory]?
	let entities: [EntityLite]?
}
struct RememberResult: Decodable { let memory_id: String }

// MARK: - Client

enum RillError: LocalizedError {
	case http(Int, String)
	case noConfig
	case transport(String)
	var errorDescription: String? {
		switch self {
		case .http(let code, let msg): return "rill \(code): \(msg)"
		case .noConfig: return "no host/token configured"
		case .transport(let m): return m
		}
	}
}

struct RillClient {
	let host: String   // e.g. https://rill.example.com
	let token: String

	private var base: URL? { URL(string: host.replacingOccurrences(of: "/+$", with: "", options: .regularExpression)) }

	private func request(_ method: String, _ path: String, body: Data? = nil, project: String? = nil) async throws -> Data {
		guard !host.isEmpty, !token.isEmpty, let root = base,
		      let url = URL(string: path, relativeTo: root) else { throw RillError.noConfig }
		var req = URLRequest(url: url)
		req.httpMethod = method
		req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
		req.setValue("application/json", forHTTPHeaderField: "Content-Type")
		req.setValue("rill-sidecar", forHTTPHeaderField: "X-Agent-Harness")
		if let project, !project.isEmpty {
			req.setValue(project, forHTTPHeaderField: "X-Rill-Project")
		}
		req.httpBody = body
		req.timeoutInterval = 12
		do {
			let (data, resp) = try await URLSession.shared.data(for: req)
			let code = (resp as? HTTPURLResponse)?.statusCode ?? 0
			guard (200..<300).contains(code) else {
				let msg = String(data: data, encoding: .utf8) ?? ""
				throw RillError.http(code, String(msg.prefix(200)))
			}
			return data
		} catch let e as RillError {
			throw e
		} catch {
			throw RillError.transport(error.localizedDescription)
		}
	}

	// --- Connection ---
	func ping() async -> Bool {
		(try? await request("GET", "/api/ping")) != nil
	}

	// --- Memories ---
	func listMemories(limit: Int = 50) async throws -> [Memory] {
		let data = try await request("GET", "/api/memories?limit=\(limit)")
		return try JSONDecoder().decode(MemoriesResponse.self, from: data).memories ?? []
	}

	func recall(_ query: String, kind: String? = nil, strategy: String = "auto", k: Int = 20) async throws -> (memories: [Memory], entities: [EntityLite], findings: [SearchFinding], caution: String?) {
		var body: [String: Any] = ["query": query, "strategy": strategy, "k": k]
		if let kind { body["kind"] = kind }
		let data = try await request("POST", "/api/recall",
			body: try JSONSerialization.data(withJSONObject: body))
		let r = try JSONDecoder().decode(MemoriesResponse.self, from: data)
		return (r.memories ?? [], r.entities ?? [], r.findings ?? [], r.caution)
	}

	func memoryDetail(_ id: String) async throws -> Memory {
		let data = try await request("GET", "/api/memory/\(idTail(id))")
		return try JSONDecoder().decode(Memory.self, from: data)
	}

	func remember(_ text: String, project: String? = nil) async throws -> RememberResult {
		let data = try await request("POST", "/api/remember",
			body: try JSONEncoder().encode(["memory": text]), project: project)
		return try JSONDecoder().decode(RememberResult.self, from: data)
	}

	func editMemory(_ id: String, memory: String) async throws -> Memory {
		try await patch(id, body: ["memory": memory])
	}

	func setPinned(_ id: String, _ pinned: Bool) async throws -> Memory {
		try await patch(id, body: ["pinned": pinned])
	}

	private func patch<T: Encodable>(_ id: String, body: T) async throws -> Memory {
		let data = try await request("PATCH", "/api/memory/\(idTail(id))", body: try JSONEncoder().encode(body))
		return try JSONDecoder().decode(Memory.self, from: data)
	}

	func forget(_ id: String) async throws {
		_ = try await request("DELETE", "/api/memory/\(idTail(id))")
	}

	// --- Settings (admin scope) ---
	func getSettingsMap() async throws -> [String: String] {
		let data = try await request("GET", "/api/settings")
		struct S: Codable { let key: String; let value: String? }
		struct Resp: Codable { let settings: [S] }
		let r = try JSONDecoder().decode(Resp.self, from: data)
		var out: [String: String] = [:]
		for s in r.settings { if let v = s.value { out[s.key] = v } }
		return out
	}

	func updateSetting(_ key: String, _ value: String) async throws {
		let body = try JSONSerialization.data(withJSONObject: ["key": key, "value": value])
		_ = try await request("PATCH", "/api/settings", body: body)
	}

	// The REST router strips/normalizes a "memory:" prefix; pass the tail so the
	// path stays clean whether the id arrives as "memory:abc" or "abc".
	private func idTail(_ id: String) -> String {
		let raw = id.hasPrefix("memory:") ? String(id.dropFirst("memory:".count)) : id
		return raw.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? raw
	}
}
