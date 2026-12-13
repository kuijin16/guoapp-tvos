import SwiftUI

/// 集数筛选条件（按最近观看记录的集数过滤）。
private enum EpisodeFilter: Int, CaseIterable, Identifiable {
    case all = 0
    case ep2 = 2
    case ep5 = 5
    case ep10 = 10
    case ep50 = 50
    case ep100 = 100

    var id: Int { rawValue }

    var title: String {
        switch self {
        case .all: return "全部（看过的）"
        case .ep2: return "看过 2 集+"
        case .ep5: return "看过 5 集+"
        case .ep10: return "看过 10 集+"
        case .ep50: return "看过 50 集+"
        case .ep100: return "看过 100 集+"
        }
    }

    func matches(_ entry: WatchProgress) -> Bool {
        self == .all || entry.episode >= rawValue
    }
}

/// 按观看日期分组的记录区块。
private struct WatchDateSection: Identifiable {
    let date: Date
    let title: String
    let items: [CollapsedSeriesItem<WatchProgress>]

    var id: Date { date }

    static func group(
        _ items: [CollapsedSeriesItem<WatchProgress>],
        calendar: Calendar = .current,
        now: Date = Date()
    ) -> [WatchDateSection] {
        var buckets: [Date: [CollapsedSeriesItem<WatchProgress>]] = [:]
        for collapsed in items {
            let day = calendar.startOfDay(for: collapsed.item.updatedAt)
            buckets[day, default: []].append(collapsed)
        }
        return buckets.keys.sorted(by: >).map { day in
            WatchDateSection(
                date: day,
                title: label(for: day, calendar: calendar, now: now),
                items: buckets[day] ?? []
            )
        }
    }

    private static func label(for day: Date, calendar: Calendar, now: Date) -> String {
        if calendar.isDateInToday(day) { return "今天" }
        if calendar.isDateInYesterday(day) { return "昨天" }
        let comps = calendar.dateComponents([.year, .month, .day], from: day)
        let year = comps.year ?? 0
        let month = comps.month ?? 0
        let dayOfMonth = comps.day ?? 0
        if year == calendar.component(.year, from: now) {
            return "\(month)月\(dayOfMonth)日"
        }
        return "\(year)年\(month)月\(dayOfMonth)日"
    }
}

/// 追剧页：顶部集数筛选 + 按观看日期倒序分组的多列网格 + 我的追剧多列网格。
struct MyListView: View {
    @EnvironmentObject private var store: Store
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @StateObject private var launcher = PlaybackLauncher()
    @State private var path: [Drama] = []
    @State private var openedFollowHook = false
    @State private var selectedFilter: EpisodeFilter = .ep2
    @State private var allHistory: [CollapsedSeriesItem<WatchProgress>] = []
    @State private var filteredCount = 0
    @State private var dateSections: [WatchDateSection] = []

    var body: some View {
        NavigationStack(path: $path) {
            content
                .navigationDestination(for: Drama.self) { drama in
                    DetailView(drama: drama)
                }
                .navigationDestination(for: ProducerRoute.self) { route in
                    ProducerView(drama: route.drama)
                }
        }
        .playbackLauncher(launcher)
        .onAppear(perform: rebuildHistory)
        .onChange(of: store.progress) { _ in rebuildHistory() }
        .onChange(of: selectedFilter) { _ in updateHistorySections() }
        .task {
            // 开发验证用：启动参数 -GUOAppOpenFollow N 直接打开「我的追剧」第 N 部的详情（只对这次启动有效）。
            if !openedFollowHook,
               let index = Int(UserDefaults.standard.string(forKey: "GUOAppOpenFollow") ?? ""),
               store.follows.indices.contains(index) {
                openedFollowHook = true
                path.append(store.follows[index].drama)
            }
        }
    }

    @ViewBuilder
    private var content: some View {
        if store.progress.isEmpty && store.follows.isEmpty {
            TVStatusView(
                icon: "heart.text.square",
                title: "还没有追剧",
                message: "在详情页按「追剧」，或看过的短剧，都会出现在这里",
                expands: false
            )
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .padding(.horizontal, TVTheme.pageInset)
        } else {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 40) {
                    watchHistorySection
                    followedSection
                }
                .padding(.horizontal, 80)
                .padding(.vertical, 40)
            }
        }
    }

    // MARK: - 继续观看（集数筛选 + 按日期分组多列网格）

    @ViewBuilder
    private var watchHistorySection: some View {
        if !store.progress.isEmpty {
            LazyVStack(alignment: .leading, spacing: 28) {
                shelfHeader("继续观看", hint: "按播放键或点按直接续播 · 长按查看详情或移除")
                filterBar(resultCount: filteredCount)
                if dateSections.isEmpty {
                    TVStatusView(
                        icon: "film.stack",
                        title: "没有符合条件的观看记录",
                        message: selectedFilter != .all && !allHistory.isEmpty
                            ? "当前有 \(allHistory.count) 部刚看过 1 集的记录未在此筛选下显示"
                            : "试试切换其他集数筛选，或继续看剧",
                        expands: false
                    )
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 40)
                    .transition(.opacity)
                    if selectedFilter != .all && !allHistory.isEmpty {
                        TVPrimaryButton(title: "查看全部 \(allHistory.count) 部") {
                            selectedFilter = .all
                        }
                    }
                } else {
                    ForEach(dateSections) { section in
                        dateSectionGrid(section)
                    }
                }
            }
            .animation(reduceMotion ? nil : TVTheme.feedbackAnimation, value: dateSections.isEmpty)
        }
    }

    private func rebuildHistory() {
        allHistory = SeriesGrouping.newestPartPerSeries(
            store.recentHistory, title: \.drama.title, source: \.drama.source
        )
        updateHistorySections()
    }

    private func updateHistorySections() {
        let filtered = allHistory.filter { selectedFilter.matches($0.item) }
        filteredCount = filtered.count
        dateSections = WatchDateSection.group(filtered)
    }

    private func filterBar(resultCount: Int) -> some View {
        HStack(spacing: 16) {
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 12) {
                    ForEach(EpisodeFilter.allCases) { filter in
                        TVChip(title: filter.title, isSelected: filter == selectedFilter, compact: true) {
                            selectedFilter = filter
                        }
                    }
                }
                .padding(.vertical, 8)
                .padding(.horizontal, 4)
            }
            .focusSection()
            Text("共 \(resultCount) 部")
                .font(.system(size: TVTheme.TextSize.caption, weight: .medium))
                .foregroundColor(TVTheme.textSecondary)
                .fixedSize()
        }
    }

    private func dateSectionGrid(_ section: WatchDateSection) -> some View {
        VStack(alignment: .leading, spacing: 20) {
            TVSectionHeader(
                title: section.title,
                icon: "calendar",
                trailing: "\(section.items.count) 部"
            )
            LazyVGrid(columns: TVTheme.posterColumns(), spacing: 32) {
                ForEach(section.items, id: \.item.drama.id) { collapsed in
                    historyPosterCard(collapsed)
                }
            }
            .focusSection()
            .prefetchesOnPosterFocus(section.items.map(\.item.drama))
        }
    }

    private func historyPosterCard(_ collapsed: CollapsedSeriesItem<WatchProgress>) -> some View {
        let entry = collapsed.item
        let status = WatchStatus(
            latestEpisode: entry.episode,
            position: entry.position,
            duration: entry.duration,
            totalEpisodes: entry.drama.episodes
        )
        return TVPosterCard(
            drama: entry.drama,
            title: collapsed.seriesTitle,
            subtitle: historySubtitle(collapsed, status: status),
            progress: status.seriesFraction,
            badge: store.updateBadge(for: entry.drama.id),
            isLoading: launcher.loadingDramaID == entry.drama.id,
            onSelect: { launcher.play(entry.drama, store: store) }
        )
        .onPlayPauseCommand { launcher.play(entry.drama, store: store) }
        .contextMenu {
            Button {
                path.append(entry.drama)
            } label: {
                Label("查看详情", systemImage: "info.circle")
            }
            Button(role: .destructive) {
                store.deleteHistory(for: entry.drama)
            } label: {
                Label("从观看记录中移除", systemImage: "trash")
            }
        }
    }

    // MARK: - 我的追剧

    @ViewBuilder
    private var followedSection: some View {
        if !store.follows.isEmpty {
            VStack(alignment: .leading, spacing: 20) {
                shelfHeader("我的追剧", hint: "共 \(store.follows.count) 部 · 长按可取消追剧")
                LazyVGrid(columns: TVTheme.posterColumns(), spacing: 32) {
                    ForEach(store.follows, id: \.drama.id) { follow in
                        TVPosterCard(
                            drama: follow.drama,
                            subtitle: followCaption(follow.drama),
                            badge: store.updateBadge(for: follow.drama.id),
                            isLoading: launcher.loadingDramaID == follow.drama.id
                        )
                        .onPlayPauseCommand { launcher.play(follow.drama, store: store) }
                        .contextMenu {
                            Button(role: .destructive) {
                                store.toggleFollow(follow.drama)
                            } label: {
                                Label("取消追剧", systemImage: "bookmark.slash")
                            }
                        }
                    }
                }
                .focusSection()
                .prefetchesOnPosterFocus(store.follows.map(\.drama))
            }
        }
    }

    private func historySubtitle(_ collapsed: CollapsedSeriesItem<WatchProgress>, status: WatchStatus) -> String {
        [collapsed.partLabel, status.cardCaption]
            .compactMap { $0 }
            .filter { !$0.isEmpty }
            .joined(separator: " · ")
    }

    private func followCaption(_ drama: Drama) -> String {
        let latest = store.latestProgress(for: drama.id)
        // 追剧里存的是目录版剧信息，观看记录里是详情版：哪边知道总集数就用哪边。
        let total = max(drama.episodes, latest?.drama.episodes ?? 0)
        return WatchStatus(
            latestEpisode: latest?.episode,
            position: latest?.position ?? 0,
            duration: latest?.duration ?? 0,
            totalEpisodes: total
        ).posterCaption
    }

    private func shelfHeader(_ title: String, hint: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 16) {
            Text(title)
                .font(.system(size: TVTheme.TextSize.headline, weight: .bold))
                .foregroundColor(TVTheme.textPrimary)
            Text(hint)
                .font(.system(size: TVTheme.TextSize.caption))
                .foregroundColor(TVTheme.textTertiary)
        }
    }
}
