import CoreGraphics
import Foundation

/// 海报焦点预取（只预取封面和详情，不 resolve、不预热播放）：
/// - 封面：焦点停留片刻后低优先级加载，扫过时取消余下的封面；
/// - 详情：焦点停 0.5 秒后取这部剧的详情，同一时间最多取一个（PrefetchSlot），
///   结果放进 3 分钟有效的 TimedCache，进详情页 / 按播放键时直接命中。
/// 缓存在这里而不在 CoreClient 里：CoreClient 的缓存保持原样。
@MainActor
final class DetailPrefetch {
    static let shared = DetailPrefetch()
    static let maxAge: TimeInterval = 180
    static let debounce: Duration = .milliseconds(500)
    static let maxEntries = 40
    /// 预取封面用的海报尺寸（与 TVPosterImage 默认一致）。
    static let posterPoints: CGFloat = 462

    private let cache = TimedCache<DramaDetail>(maxAge: DetailPrefetch.maxAge, maxEntries: DetailPrefetch.maxEntries)
    private var slot = PrefetchSlot<Drama>()
    private var pending: Task<Void, Never>?
    private var posterTask: Task<Void, Never>?

    /// 详情：3 分钟内取过就直接用，否则向核心取并存起来（失败不存）。
    func detail(for drama: Drama) async throws -> DramaDetail {
        try await cache.value(for: drama.id) {
            try await CoreClient.shared.detail(drama: drama)
        }
    }

    func focused(_ drama: Drama, nearby: [Drama], scale: CGFloat) {
        posterTask?.cancel()
        posterTask = Task(priority: .utility) {
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled else { return }
            let pixels = ImageDownsampler.maxPixelSize(forPoints: Self.posterPoints, scale: scale)
            await PosterCache.shared.prefetch(nearby, maxPixelSize: pixels)
        }
        pending?.cancel()
        pending = Task { [weak self] in
            try? await Task.sleep(for: Self.debounce)
            guard !Task.isCancelled else { return }
            await self?.prefetchDetail(drama)
        }
    }

    private func prefetchDetail(_ drama: Drama) async {
        guard await cache.cachedValue(for: drama.id) == nil, var current = slot.request(drama) else { return }
        while true {
            _ = try? await detail(for: current)
            guard let next = slot.finished() else { return }
            current = next
        }
    }
}
