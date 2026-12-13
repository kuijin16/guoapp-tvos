import SwiftUI

/// 设置页「红果账号」区块：扫码登录、同步状态、切换账号、退出登录与过期提醒。
struct HongguoAccountSection: View {
    @EnvironmentObject private var store: Store
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var manualSyncInFlight = false
    @State private var showLogin = false
    @State private var confirmLogout = false

    var body: some View {
        TVSettingGroup(title: "红果账号") {
            if let account = store.hongguoAccount {
                loggedInContent(account)
            } else {
                loggedOutContent
            }
        }
        .fullScreenCover(isPresented: $showLogin) {
            HongguoLoginView()
        }
        .confirmationDialog("退出红果账号？", isPresented: $confirmLogout, titleVisibility: .visible) {
            Button("退出登录", role: .destructive) { store.logoutHongguo() }
            Button("取消", role: .cancel) {}
        } message: {
            Text("会清除账号登录状态，但保留本机已保存的观看记录。")
        }
    }

    @ViewBuilder
    private var loggedOutContent: some View {
        TVValueRow(title: "扫码登录红果（同步手机观看记录）", value: "未登录") {
            showLogin = true
        }
        TVSettingDivider()
        Text("登录后自动从手机端同步观看历史与进度，不占用 Caches 空间。")
            .font(.system(size: TVTheme.TextSize.caption2))
            .foregroundColor(TVTheme.textTertiary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 28)
            .padding(.vertical, 14)
    }

    @ViewBuilder
    private func loggedInContent(_ account: HongguoAccount) -> some View {
        if store.authExpired {
            TVSettingRow {
                showLogin = true
            } label: {
                HStack(spacing: 14) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .font(.system(size: TVTheme.TextSize.body))
                        .foregroundColor(TVTheme.accent)
                    VStack(alignment: .leading, spacing: 4) {
                        Text("登录状态已过期")
                            .font(.system(size: TVTheme.TextSize.body, weight: .semibold))
                            .foregroundColor(TVTheme.accent)
                        Text("点击重新扫码登录，恢复手机端同步")
                            .font(.system(size: TVTheme.TextSize.caption2))
                            .foregroundColor(TVTheme.textSecondary)
                    }
                    Spacer()
                    Image(systemName: "chevron.right")
                        .font(.system(size: TVTheme.TextSize.caption2, weight: .semibold))
                        .foregroundColor(TVTheme.textTertiary)
                }
            }
            TVSettingDivider()
        }

        accountHeaderRow(account)
        TVSettingDivider()
        syncRow
        TVSettingDivider()
        TVValueRow(title: "切换账号", value: "") {
            showLogin = true
        }
        TVSettingDivider()
        TVSettingRow {
            confirmLogout = true
        } label: {
            Text("退出登录")
                .font(.system(size: TVTheme.TextSize.body, weight: .medium))
                .foregroundColor(TVTheme.accent)
        }
    }

    private var syncRow: some View {
        let syncing = manualSyncInFlight || store.cloudSyncState == .syncing
        return TVSettingRow {
            guard !syncing else { return }
            manualSyncInFlight = true
            Task {
                defer { manualSyncInFlight = false }
                await store.syncHongguoCloudHistory(force: true)
            }
        } label: {
            Text("立即同步")
                .font(.system(size: TVTheme.TextSize.body, weight: .medium))
            Spacer()
            Text(syncing ? "正在同步…" : syncStatusLabel)
                .font(.system(size: TVTheme.TextSize.body))
                .foregroundColor(TVTheme.textSecondary)
            ZStack {
                Image(systemName: "chevron.right")
                    .font(.system(size: TVTheme.TextSize.caption2, weight: .semibold))
                    .foregroundColor(TVTheme.textTertiary)
                    .opacity(syncing ? 0 : 1)
                if syncing {
                    ProgressView()
                        .controlSize(.small)
                        .accessibilityHidden(true)
                        .transition(.opacity)
                }
            }
            .frame(width: 28)
        }
        .animation(reduceMotion ? nil : TVTheme.feedbackAnimation, value: syncing)
    }

    private func accountHeaderRow(_ account: HongguoAccount) -> some View {
        HStack(spacing: 16) {
            Image(systemName: "person.crop.circle.fill")
                .font(.system(size: TVTheme.TextSize.headline))
                .foregroundColor(TVTheme.textSecondary)
            VStack(alignment: .leading, spacing: 4) {
                Text(account.nickname.isEmpty ? "红果用户" : account.nickname)
                    .font(.system(size: TVTheme.TextSize.body, weight: .semibold))
                    .foregroundColor(TVTheme.textPrimary)
                if !account.userId.isEmpty {
                    Text("ID: \(account.userId)")
                        .font(.system(size: TVTheme.TextSize.caption2))
                        .foregroundColor(TVTheme.textSecondary)
                }
            }
            Spacer()
        }
        .padding(.horizontal, 28)
        .padding(.vertical, 20)
    }

    private var syncStatusLabel: String {
        switch store.cloudSyncState {
        case .syncing:
            return "正在同步…"
        case .error(let message):
            return store.authExpired ? "需重新扫码" : "同步失败：\(message)"
        case .idle:
            guard let date = store.lastCloudSyncAt else { return "未同步" }
            let time = Self.timeFormatter.string(from: date)
            if let count = store.lastCloudSyncCount {
                return "已同步 \(count) 条 · \(time)"
            }
            return "已同步 · \(time)"
        }
    }

    private static let timeFormatter: DateFormatter = {
        let formatter = DateFormatter()
        formatter.dateFormat = "HH:mm"
        return formatter
    }()
}
