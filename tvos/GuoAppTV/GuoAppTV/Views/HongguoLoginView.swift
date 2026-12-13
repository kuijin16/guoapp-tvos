import SwiftUI
import UIKit

/// 红果扫码登录弹窗：展示二维码并每 2 秒轮询登录状态。
struct HongguoLoginView: View {
    @EnvironmentObject private var store: Store
    @Environment(\.dismiss) private var dismiss

    @State private var phase: Phase = .loading
    @State private var qrImage: UIImage?
    @State private var refreshTrigger = 0
    @FocusState private var focusedAction: LoginAction?

    private enum LoginAction: Hashable { case refresh }

    private enum Phase: Equatable {
        case loading
        case pending
        case scanned
        case confirmed
        case expired(String)
        case failed(String)
    }

    var body: some View {
        HStack(spacing: 88) {
            qrBox
            VStack(alignment: .leading, spacing: 36) {
                header
                statusView
                actions
            }
            .frame(maxWidth: 640, alignment: .leading)
        }
        .padding(.horizontal, 96)
        .padding(.vertical, 64)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(TVTheme.background.ignoresSafeArea())
        .task(id: refreshTrigger) {
            await runLoginFlow()
        }
        .onChange(of: needsRefresh) { expired in
            if expired { focusedAction = .refresh }
        }
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("扫码登录红果")
                .font(.system(size: 56, weight: .bold))
                .foregroundColor(TVTheme.textPrimary)
            Text("登录后自动同步手机端观看记录与进度")
                .font(.system(size: TVTheme.TextSize.body))
                .foregroundColor(TVTheme.textSecondary)
        }
    }

    private var qrBox: some View {
        ZStack {
            RoundedRectangle(cornerRadius: 36, style: .continuous)
                .fill(Color.white)
                .frame(width: 760, height: 760)
            if let qrImage {
                Image(uiImage: qrImage)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 680, height: 680)
                    .opacity(isDimmed ? 0.25 : 1)
            } else if case .loading = phase {
                ProgressView()
                    .scaleEffect(1.8)
                    .tint(TVTheme.ink)
            }
            if case .confirmed = phase {
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 140))
                    .foregroundColor(.green)
            }
            if needsRefresh {
                RoundedRectangle(cornerRadius: 36, style: .continuous)
                    .fill(TVTheme.background)
                    .frame(width: 760, height: 760)
                    .overlay {
                        VStack(spacing: 24) {
                            Image(systemName: "arrow.clockwise.circle.fill")
                                .font(.system(size: 112))
                            Text("二维码已失效")
                                .font(.system(size: 38, weight: .semibold))
                        }
                        .foregroundColor(TVTheme.textPrimary)
                    }
            }
        }
    }

    private var statusView: some View {
        Text(statusText)
            .font(.system(size: 36, weight: .semibold))
            .foregroundColor(statusColor)
            .multilineTextAlignment(.leading)
    }

    private var actions: some View {
        HStack(spacing: 24) {
            if needsRefresh {
                TVPrimaryButton(title: "刷新二维码", icon: "arrow.clockwise") {
                    refreshTrigger += 1
                }
                .focused($focusedAction, equals: .refresh)
            }
            TVSecondaryButton(title: "关闭") {
                dismiss()
            }
        }
    }

    private var isDimmed: Bool {
        switch phase {
        case .expired, .failed, .confirmed: return true
        default: return false
        }
    }

    private var needsRefresh: Bool {
        switch phase {
        case .expired, .failed: return true
        default: return false
        }
    }

    private var statusText: String {
        switch phase {
        case .loading: return "正在获取二维码…"
        case .pending: return "请用手机红果 / 抖音扫码"
        case .scanned: return "已扫码，请在手机确认登录"
        case .confirmed: return "登录成功，正在同步记录…"
        case .expired(let text), .failed(let text): return text
        }
    }

    private var statusColor: Color {
        switch phase {
        case .scanned, .confirmed: return TVTheme.textPrimary
        case .expired, .failed: return TVTheme.accent
        default: return TVTheme.textSecondary
        }
    }

    private func runLoginFlow() async {
        phase = .loading
        qrImage = nil
        do {
            let session = try await CoreClient.shared.hongguoQrStart()
            guard !Task.isCancelled else { return }
            guard let image = Self.decodeQRImage(session.qrcodeBase64) else {
                phase = .failed("二维码数据无效，请刷新重试")
                return
            }
            qrImage = image
            phase = .pending
            await pollLoop(token: session.token)
        } catch is CancellationError {
            return
        } catch {
            guard !Task.isCancelled else { return }
            phase = .failed(error.localizedDescription)
        }
    }

    private func pollLoop(token: String) async {
        while !Task.isCancelled {
            do {
                try await Task.sleep(for: .seconds(2))
                guard !Task.isCancelled else { return }
                let result = try await CoreClient.shared.hongguoQrPoll(token: token)
                guard !Task.isCancelled else { return }
                switch result.status {
                case .pending:
                    phase = .pending
                case .scanned:
                    phase = .scanned
                case .expired:
                    phase = .expired("二维码已过期，请刷新重试")
                    return
                case .cancelled:
                    phase = .expired("已取消登录，请刷新二维码重试")
                    return
                case .confirmed:
                    guard let account = result.account else {
                        phase = .failed("未获取到账号信息，请刷新重试")
                        return
                    }
                    guard store.completeHongguoLogin(account) else {
                        phase = .failed("保存登录凭证失败，请重试")
                        return
                    }
                    phase = .confirmed
                    try? await Task.sleep(for: .milliseconds(800))
                    guard !Task.isCancelled else { return }
                    dismiss()
                    return
                }
            } catch is CancellationError {
                return
            } catch {
                guard !Task.isCancelled else { return }
                phase = .failed(error.localizedDescription)
                return
            }
        }
    }

    private static func decodeQRImage(_ raw: String) -> UIImage? {
        let base64 = raw.components(separatedBy: ",").last ?? raw
        guard let data = Data(base64Encoded: base64, options: .ignoreUnknownCharacters) else { return nil }
        return UIImage(data: data)
    }
}
