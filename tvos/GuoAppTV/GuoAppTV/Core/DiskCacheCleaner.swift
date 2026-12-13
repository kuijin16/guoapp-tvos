import Foundation

/// 启动后在低优先级后台清理过期临时文件与封面磁盘缓存（只操作 tmp/ 与 Caches/covers-v1）。
enum DiskCacheCleaner {
    static let tmpTTL: TimeInterval = 24 * 60 * 60
    static let coverTTL: TimeInterval = 7 * 24 * 60 * 60
    static let coverMaxBytes: Int64 = 150 * 1024 * 1024

    static func clean(now: Date = Date()) {
        let fm = FileManager.default
        cleanExpiredTmp(in: fm.temporaryDirectory, now: now, fm: fm)
        if let caches = fm.urls(for: .cachesDirectory, in: .userDomainMask).first {
            let coversDir = caches.appendingPathComponent("covers-v1", isDirectory: true)
            cleanCovers(in: coversDir, now: now, fm: fm)
        }
    }

    private static func cleanExpiredTmp(in dir: URL, now: Date, fm: FileManager) {
        let keys: [URLResourceKey] = [.contentModificationDateKey]
        guard let items = try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: keys, options: []) else {
            return
        }
        for url in items {
            let modDate = (try? url.resourceValues(forKeys: Set(keys)))?.contentModificationDate ?? .distantPast
            if now.timeIntervalSince(modDate) > tmpTTL {
                try? fm.removeItem(at: url)
            }
        }
    }

    private static func cleanCovers(in dir: URL, now: Date, fm: FileManager) {
        let keys: [URLResourceKey] = [
            .isRegularFileKey,
            .contentModificationDateKey,
            .contentAccessDateKey,
            .totalFileAllocatedSizeKey,
            .fileSizeKey,
        ]
        guard let items = try? fm.contentsOfDirectory(
            at: dir,
            includingPropertiesForKeys: keys,
            options: [.skipsSubdirectoryDescendants]
        ) else {
            return
        }

        var remaining: [(url: URL, size: Int64, lastUsed: Date)] = []
        var totalBytes: Int64 = 0

        for url in items {
            if url.lastPathComponent.hasPrefix(".cache-write-") { continue }
            guard let values = try? url.resourceValues(forKeys: Set(keys)),
                  values.isRegularFile == true
            else { continue }

            let modDate = values.contentModificationDate ?? .distantPast
            let accessDate = values.contentAccessDate ?? .distantPast
            let lastUsed = max(modDate, accessDate)

            if now.timeIntervalSince(lastUsed) > coverTTL {
                try? fm.removeItem(at: url)
                continue
            }

            let size = Int64(values.totalFileAllocatedSize ?? values.fileSize ?? 0)
            totalBytes += size
            remaining.append((url, size, lastUsed))
        }

        guard totalBytes > coverMaxBytes else { return }
        remaining.sort { $0.lastUsed < $1.lastUsed }
        for entry in remaining where totalBytes > coverMaxBytes {
            try? fm.removeItem(at: entry.url)
            totalBytes -= entry.size
        }
    }
}
