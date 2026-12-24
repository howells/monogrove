import Foundation

enum URLSafety {
    static func isSafeHTTPS(_ url: URL) -> Bool {
        url.scheme?.lowercased() == "https"
    }

    static func isSafeAdvisory(_ url: URL) -> Bool {
        isSafeHTTPS(url)
            && url.host(percentEncoded: false)?.isEmpty == false
            && url.user(percentEncoded: false) == nil
            && url.password(percentEncoded: false) == nil
    }
}
