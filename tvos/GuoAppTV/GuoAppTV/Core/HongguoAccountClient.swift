import Foundation

struct HongguoQrSession: Sendable {
    let token: String
    let qrcodeBase64: String
    let expireSeconds: Int

    init?(dict: [String: Any]) {
        let token = dict["token"] as? String ?? ""
        let qrcodeBase64 = dict["qrcodeBase64"] as? String ?? ""
        guard !token.isEmpty, !qrcodeBase64.isEmpty else { return nil }
        self.token = token
        self.qrcodeBase64 = qrcodeBase64
        self.expireSeconds = (dict["expireSeconds"] as? NSNumber)?.intValue ?? 180
    }
}

struct HongguoQrPollResult: Sendable {
    enum Status: String, Sendable {
        case pending
        case scanned
        case expired
        case cancelled
        case confirmed
    }

    let status: Status
    let account: HongguoAccount?

    init(dict: [String: Any]) {
        let rawStatus = dict["status"] as? String ?? "pending"
        self.status = Status(rawValue: rawStatus) ?? .pending
        if let accountDict = dict["account"] as? [String: Any] {
            self.account = HongguoAccount(dict: accountDict)
        } else {
            self.account = nil
        }
    }
}

struct HongguoCloudHistoryItem: Sendable {
    let bookId: String
    let title: String
    let cover: String
    let vid: String
    let episodeIndex: Int
    let positionMs: Int
    let durationMs: Int
    let episodeCount: Int
    let updatedAtMs: Int64

    init?(dict: [String: Any]) {
        let bookId = dict["bookId"] as? String ?? ""
        guard !bookId.isEmpty else { return nil }
        self.bookId = bookId
        self.title = dict["title"] as? String ?? ""
        self.cover = dict["cover"] as? String ?? ""
        self.vid = dict["vid"] as? String ?? ""
        self.episodeIndex = max((dict["episodeIndex"] as? NSNumber)?.intValue ?? 1, 1)
        self.positionMs = max((dict["positionMs"] as? NSNumber)?.intValue ?? 0, 0)
        self.durationMs = max((dict["durationMs"] as? NSNumber)?.intValue ?? 0, 0)
        self.episodeCount = max((dict["episodeCount"] as? NSNumber)?.intValue ?? 0, 0)
        self.updatedAtMs = (dict["updatedAtMs"] as? NSNumber)?.int64Value ?? 0
    }
}

extension CoreClient {
    func hongguoQrStart() async throws -> HongguoQrSession {
        let data = try await call(["action": "hongguoQrStart"])
        guard let session = HongguoQrSession(dict: data) else {
            throw CoreError.message("获取二维码失败，请重试")
        }
        return session
    }

    func hongguoQrPoll(token: String) async throws -> HongguoQrPollResult {
        let data = try await call(["action": "hongguoQrPoll", "token": token])
        return HongguoQrPollResult(dict: data)
    }

    func setAccount(_ account: HongguoAccount?) async throws {
        var payload = account?.authPayload ?? [:]
        payload["action"] = "hongguoSetAccount"
        _ = try await call(payload)
    }

    func hongguoCloudHistory(account: HongguoAccount) async throws -> [HongguoCloudHistoryItem] {
        var payload = account.authPayload
        payload["action"] = "hongguoCloudHistory"
        let data = try await call(payload)
        let rows = data["items"] as? [Any] ?? []
        return rows.compactMap { ($0 as? [String: Any]).flatMap(HongguoCloudHistoryItem.init(dict:)) }
    }

    func hongguoReportProgress(
        account: HongguoAccount,
        bookId: String,
        vid: String,
        episodeIndex: Int,
        positionMs: Int,
        durationMs: Int,
        episodeCount: Int
    ) async throws {
        var payload = account.authPayload
        payload["action"] = "hongguoReportProgress"
        payload["bookId"] = bookId
        payload["vid"] = vid
        payload["episodeIndex"] = episodeIndex
        payload["positionMs"] = positionMs
        payload["durationMs"] = durationMs
        payload["episodeCount"] = episodeCount
        _ = try await call(payload)
    }
}
