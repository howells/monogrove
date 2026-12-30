import Foundation

@MainActor
enum TextFormat {
    private static let relative: RelativeDateTimeFormatter = {
        let formatter = RelativeDateTimeFormatter()
        formatter.unitsStyle = .full
        return formatter
    }()

    static func elapsed(since date: Date, now: Date) -> String {
        now.timeIntervalSince(date) < 60 ? "just now" : relative.localizedString(for: date, relativeTo: now)
    }

    static func count(_ value: Int, _ noun: String) -> String {
        "\(value) \(noun)\(value == 1 ? "" : "s")"
    }

    /// An error from the helper, which are written without a capital or a full stop.
    static func sentence(_ error: String) -> String {
        let firstWord = error.prefix { !$0.isWhitespace }
        // Leaves names such as package.json as they are.
        let start = firstWord.allSatisfy { $0.isLowercase } ? firstWord.prefix(1).uppercased() + error.dropFirst() : error
        return error.last.map { ".!?…".contains($0) } == false ? start + "." : start
    }
}
