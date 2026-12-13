import Foundation
import Security

/// 红果账号凭证（通过 Keychain 持久化，避开 Caches 被系统回收）。
struct HongguoAccount: Codable, Equatable, Sendable {
    var userId: String
    var nickname: String
    var avatarUrl: String
    var cookie: String
    var ttToken: String
    var deviceId: String
    var installId: String
    var deviceCookie: String

    init(
        userId: String,
        nickname: String,
        avatarUrl: String,
        cookie: String,
        ttToken: String,
        deviceId: String,
        installId: String,
        deviceCookie: String
    ) {
        self.userId = userId
        self.nickname = nickname
        self.avatarUrl = avatarUrl
        self.cookie = cookie
        self.ttToken = ttToken
        self.deviceId = deviceId
        self.installId = installId
        self.deviceCookie = deviceCookie
    }

    init?(dict: [String: Any]) {
        let userId = dict["userId"] as? String ?? ""
        let cookie = dict["cookie"] as? String ?? ""
        let ttToken = dict["ttToken"] as? String ?? ""
        guard !userId.isEmpty || !cookie.isEmpty || !ttToken.isEmpty else { return nil }
        self.userId = userId
        self.nickname = dict["nickname"] as? String ?? ""
        self.avatarUrl = dict["avatarUrl"] as? String ?? ""
        self.cookie = cookie
        self.ttToken = ttToken
        self.deviceId = dict["deviceId"] as? String ?? ""
        self.installId = dict["installId"] as? String ?? ""
        self.deviceCookie = dict["deviceCookie"] as? String ?? ""
    }

    /// 传给 Go 核心云端接口的鉴权字段。
    var authPayload: [String: Any] {
        [
            "cookie": cookie,
            "ttToken": ttToken,
            "deviceId": deviceId,
            "installId": installId,
            "deviceCookie": deviceCookie,
        ]
    }
}

enum AccountKeychain {
    private static let service = "app.duanju.guoapptv.hongguo-account"
    private static let accountKey = "current"

    private static var baseQuery: [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: accountKey,
        ]
    }

    static func load() -> HongguoAccount? {
        var query = baseQuery
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        guard status == errSecSuccess, let data = result as? Data else { return nil }
        return try? JSONDecoder().decode(HongguoAccount.self, from: data)
    }

    static func save(_ account: HongguoAccount) {
        guard let data = try? JSONEncoder().encode(account) else { return }
        SecItemDelete(baseQuery as CFDictionary)
        var query = baseQuery
        query[kSecValueData as String] = data
        query[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        SecItemAdd(query as CFDictionary, nil)
    }

    static func clear() {
        SecItemDelete(baseQuery as CFDictionary)
    }
}
