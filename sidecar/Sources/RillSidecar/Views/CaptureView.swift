// CaptureView.swift — the home/hero: capture card + recent list (or empty state).

import SwiftUI

struct CaptureView: View {
	@EnvironmentObject var theme: ThemeManager
	@EnvironmentObject var state: AppState
	@FocusState private var captureFocused: Bool

	var body: some View {
		let t = theme.tokens
		VStack(spacing: 0) {
			// Pinned capture surface — the primary action stays put; only the
			// recent list below scrolls (matches the design + quick-capture norm).
			VStack(alignment: .leading, spacing: 12) {
				captureCard
				if let message = state.captureError ?? state.errorMessage {
					Text(message).font(.system(size: 12)).foregroundColor(t.destructive).lineLimit(3)
				}
				recentHeader
			}
			.padding(.horizontal, 12).padding(.top, 12).padding(.bottom, 8)

			ScrollView {
				VStack(alignment: .leading, spacing: 0) {
					if state.loading && state.memories.isEmpty {
						ProgressView().controlSize(.small).frame(maxWidth: .infinity).padding(.vertical, 24)
					} else if let err = state.errorMessage, state.memories.isEmpty {
						errorBlock(err)
					} else if state.memories.isEmpty {
						EmptyState()
					} else {
						LazyVStack(spacing: 1) {
							ForEach(state.memories) { MemoryRowView(memory: $0) }
						}
					}
				}
				.padding(.horizontal, 12).padding(.bottom, 12)
			}
		}
		.background(t.bg)
		.onAppear { captureFocused = true }
	}

	// MARK: Capture card

	private var captureCard: some View {
		let t = theme.tokens
		return VStack(alignment: .leading, spacing: 9) {
			ZStack(alignment: .topLeading) {
				if state.draftText.isEmpty {
					Text("Remember something…  (⌘↵ to save)")
						.font(.system(size: 13.5))
						.foregroundColor(t.textFaint)
						.padding(.horizontal, 5).padding(.top, 8)
						.allowsHitTesting(false)
				}
				TextEditor(text: $state.draftText)
					.font(.system(size: 13.5))
					.foregroundColor(t.text)
					.scrollContentBackground(.hidden)
					.frame(minHeight: 58, maxHeight: 120)
					.focused($captureFocused)
			}

			Divider().overlay(t.border)

			HStack(spacing: 6) {
				Mono(state.defaultProject.isEmpty ? "Global" : state.defaultProject, size: 10.5, color: t.textFaint)
					.lineLimit(1)
				Spacer(minLength: 4)
				saveButton.fixedSize()
			}
		}
		.padding(11)
		.background(RoundedRectangle(cornerRadius: 7).fill(t.bg))
		.overlay(RoundedRectangle(cornerRadius: 7).stroke(t.borderStrong, lineWidth: 1))
	}

	private var saveButton: some View {
		let t = theme.tokens
		let active = !state.draftText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !state.saving
		return Button { Task { await state.save() } } label: {
			HStack(spacing: 4) {
				Mono("⌘↵", size: 10, weight: .semibold, color: active ? t.accentFg : t.textFaint)
				Text(state.saving ? "Saving…" : "Save").font(.system(size: 12, weight: .semibold))
					.foregroundColor(active ? t.accentFg : t.textFaint)
			}
			.padding(.horizontal, 10).padding(.vertical, 5)
			.background(RoundedRectangle(cornerRadius: 6).fill(active ? t.accent : t.surface2))
		}
		.buttonStyle(.plain)
		.disabled(!active)
		.keyboardShortcut(.return, modifiers: .command)
	}

	private var recentHeader: some View {
		HStack(spacing: 6) {
			Mono("RECENT", size: 10, weight: .semibold, color: theme.tokens.textFaint)
			if !state.memories.isEmpty {
				Mono("\(state.memories.count)", size: 10, color: theme.tokens.textFaint)
			}
			Spacer()
		}
		.padding(.top, 2)
	}

	private func errorBlock(_ msg: String) -> some View {
		let t = theme.tokens
		return VStack(spacing: 6) {
			Image(systemName: "wifi.exclamationmark").font(.system(size: 22)).foregroundColor(t.destructive)
			Text("Can't reach rill").font(.system(size: 14, weight: .semibold)).foregroundColor(t.text)
			Text(msg).font(.system(size: 11)).foregroundColor(t.textDim)
				.multilineTextAlignment(.center).lineLimit(3)
			Button("Open settings") { state.pane = .settings }
				.font(.system(size: 12)).foregroundColor(t.accent).buttonStyle(.plain)
		}
		.frame(maxWidth: .infinity).padding(.vertical, 28)
	}
}
