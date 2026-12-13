import Foundation

extension Store {
    func syncHongguoAccountToCore() async {
        try? await CoreClient.shared.setAccount(hongguoAccount)
    }

    func completeHongguoLogin(_ account: HongguoAccount) {
        AccountKeychain.save(account)
        hongguoAccount = account
        authExpired = false
        cloudSyncState = .idle
        lastCloudSyncCount = nil
        Task {
            await syncHongguoAccountToCore()
            NotificationCenter.default.post(name: .hongguoAccountChanged, object: nil)
            await syncHongguoCloudHistory(force: true)
        }
    }

    func logoutHongguo() {
        AccountKeychain.clear()
        hongguoAccount = nil
        authExpired = false
        cloudSyncState = .idle
        lastCloudSyncAt = nil
        lastCloudSyncCount = nil
        Task {
            await syncHongguoAccountToCore()
            NotificationCenter.default.post(name: .hongguoAccountChanged, object: nil)
        }
    }

    func syncHongguoCloudHistory(force: Bool = false) async {
        guard let account = hongguoAccount else { return }
        await syncHongguoAccountToCore()
        guard cloudSyncState != .syncing else { return }
        if !force, let last = lastCloudSyncAt, Date().timeIntervalSince(last) < 30 {
            return
        }
        cloudSyncState = .syncing
        do {
            let items = try await CoreClient.shared.hongguoCloudHistory(account: account)
            mergeCloudHistory(items)
            authExpired = false
            lastCloudSyncAt = Date()
            lastCloudSyncCount = items.count
            cloudSyncState = .idle
        } catch {
            if (error as? CoreError)?.code == "AUTH_EXPIRED" {
                authExpired = true
                cloudSyncState = .error("登录已过期，请重新扫码")
            } else {
                cloudSyncState = .error(error.localizedDescription)
            }
        }
    }

    func reportHongguoProgress(
        drama: Drama,
        episode: Episode,
        position: Double,
        duration: Double,
        episodeCount: Int
    ) {
        guard let account = hongguoAccount, !authExpired, drama.source == "hongguo" else { return }
        let bookId = Self.hongguoBookId(for: drama)
        guard !bookId.isEmpty else { return }
        let vid = (episode.requestJSON()["vid"] as? String).flatMap { $0.isEmpty ? nil : $0 } ?? episode.id
        let positionMs = max(Int(position * 1000), 0)
        let durationMs = max(Int(duration * 1000), 0)
        let count = max(episodeCount, episode.number)

        Task {
            do {
                try await CoreClient.shared.hongguoReportProgress(
                    account: account,
                    bookId: bookId,
                    vid: vid,
                    episodeIndex: episode.number,
                    positionMs: positionMs,
                    durationMs: durationMs,
                    episodeCount: count
                )
            } catch {
                if (error as? CoreError)?.code == "AUTH_EXPIRED" {
                    self.authExpired = true
                }
            }
        }
    }

    private func mergeCloudHistory(_ items: [HongguoCloudHistoryItem]) {
        guard !items.isEmpty else { return }
        var merged = progress
        var changed = false

        for item in items {
            guard let entry = mergedEntry(for: item, in: merged) else { continue }
            if let index = merged.firstIndex(where: { $0.episodeKey == entry.episodeKey }) {
                merged[index] = entry
            } else {
                merged.append(entry)
            }
            changed = true
        }
        if changed {
            replaceProgress(merged)
        }
    }

    private func mergedEntry(for item: HongguoCloudHistoryItem, in entries: [WatchProgress]) -> WatchProgress? {
        let dramaId = "hongguo:\(item.bookId)"
        let localBest = entries.filter { $0.drama.id == dramaId }.max { $0.updatedAt < $1.updatedAt }
        let cloudDate = item.updatedAtMs > 0
            ? Date(timeIntervalSince1970: Double(item.updatedAtMs) / 1000.0)
            : Date()
        let cloudPosition = Double(item.positionMs) / 1000.0

        if let localBest, !shouldCloudWin(item: item, cloudDate: cloudDate, cloudPosition: cloudPosition, local: localBest) {
            return nil
        }

        let drama = mergedDrama(for: item, dramaId: dramaId, existing: localBest?.drama)
        let effectiveDate = localBest.map {
            item.episodeIndex > $0.episode ? max(cloudDate, $0.updatedAt.addingTimeInterval(0.001)) : cloudDate
        } ?? cloudDate

        return WatchProgress(
            drama: drama,
            episode: item.episodeIndex,
            episodeTitle: "第\(item.episodeIndex)集",
            position: cloudPosition,
            duration: Double(item.durationMs) / 1000.0,
            updatedAt: effectiveDate
        )
    }

    private func shouldCloudWin(
        item: HongguoCloudHistoryItem,
        cloudDate: Date,
        cloudPosition: Double,
        local: WatchProgress
    ) -> Bool {
        if item.episodeIndex != local.episode {
            return item.episodeIndex > local.episode
        }
        let delta = cloudDate.timeIntervalSince(local.updatedAt)
        if abs(delta) >= 1 {
            return delta > 0
        }
        return cloudPosition > local.position
    }

    private func mergedDrama(for item: HongguoCloudHistoryItem, dramaId: String, existing: Drama?) -> Drama {
        if var drama = existing {
            drama.episodes = max(drama.episodes, item.episodeCount)
            if drama.title.isEmpty || drama.title == "短剧", !item.title.isEmpty { drama.title = item.title }
            if drama.cover.isEmpty, !item.cover.isEmpty { drama.cover = item.cover }
            return drama
        }
        return Drama(dict: [
            "id": dramaId,
            "source": "hongguo",
            "sourceId": item.bookId,
            "title": item.title,
            "cover": item.cover,
            "episodes": item.episodeCount,
        ])
    }

    private static func hongguoBookId(for drama: Drama) -> String {
        if !drama.sourceId.isEmpty { return drama.sourceId }
        if drama.id.hasPrefix("hongguo:") { return String(drama.id.dropFirst("hongguo:".count)) }
        return drama.id
    }
}
