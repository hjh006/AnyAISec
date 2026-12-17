import AppKit
import Foundation
import QuartzCore

private let files = FileManager.default
private let home = files.homeDirectoryForCurrentUser
private let state = home.appendingPathComponent("Library/Application Support/Scarlet Plume/endpoint-discovery", isDirectory: true)
private let profileFile = state.appendingPathComponent("device.json")
private let localProfile = home.appendingPathComponent("Library/Application Support/Scarlet Plume/endpoint-8890/local-device.json")
private let statusFile = state.appendingPathComponent("last-collection.json")
private let scopeFile = state.appendingPathComponent("discovery-scope.json")
private let launchDirectory = home.appendingPathComponent("Library/LaunchAgents", isDirectory: true)
private let label = "com.scarletplume.endpoint-discovery"
private let priorLabel = "com.scarletplume.endpoint-ai-discovery-8890"
private let jobFile = launchDirectory.appendingPathComponent(label + ".plist")
private let guiDomain = "gui/\(getuid())"

struct DeviceProfile: Decodable, Equatable {
    let origin: String
    let workspace: String
    let sourceId: Int
    let sourceName: String
    let environment: [String: String]

    static let keys = ["SCARLET_OPERATIONS_TOKEN", "SCARLET_ENDPOINT_KEY_HEX", "SCARLET_ENDPOINT_SCOPE", "SCARLET_ENDPOINT_DEVICE_ID"]

    func validate() throws {
        guard let url = URLComponents(string: origin), let host = url.host, let scheme = url.scheme,
              url.user == nil, url.password == nil, url.query == nil, url.fragment == nil,
              url.path.isEmpty || url.path == "/",
              scheme == "https" || (scheme == "http" && ["127.0.0.1", "localhost", "::1", "[::1]"].contains(host)),
              workspace.range(of: #"^[A-Za-z0-9_-]{1,80}$"#, options: .regularExpression) != nil,
              sourceId > 0, !sourceName.isEmpty, sourceName.count <= 80,
              Set(environment.keys) == Set(Self.keys),
              let token = environment[Self.keys[0]], !token.isEmpty, token.count <= 1024,
              token.rangeOfCharacter(from: .whitespacesAndNewlines) == nil,
              let key = environment[Self.keys[1]], key.range(of: #"^[0-9a-fA-F]{64}$"#, options: .regularExpression) != nil,
              let scope = environment[Self.keys[2]], (1...80).contains(scope.utf8.count),
              let device = environment[Self.keys[3]], (1...256).contains(device.utf8.count) else {
            throw CollectorError.message("设备配置格式无效。")
        }
    }
}

enum CollectorError: LocalizedError {
    case message(String)

    var errorDescription: String? {
        switch self { case .message(let text): return text }
    }
}

// Enrollment files provide the credentials, never their own additional permissions.
private struct ScopeGrant: Codable {
    let sourceId: Int
    let workspace: String
    let origin: String
    let scope: DiscoveryScope
}

func approvedScope(for profile: DeviceProfile) -> DiscoveryScope {
    guard let info = try? files.attributesOfItem(atPath: scopeFile.path),
          info[.type] as? FileAttributeType == .typeRegular,
          (info[.ownerAccountID] as? NSNumber)?.uint32Value == getuid(),
          (info[.posixPermissions] as? NSNumber)?.intValue == 0o600,
          let size = info[.size] as? NSNumber, size.intValue <= 16_384,
          let data = try? Data(contentsOf: scopeFile),
          let grant = try? JSONDecoder().decode(ScopeGrant.self, from: data),
          grant.sourceId == profile.sourceId, grant.origin == profile.origin,
          grant.workspace == profile.workspace else { return .basic }
    return grant.scope
}

func setScope(_ scope: DiscoveryScope, for profile: DeviceProfile) throws {
    let changed = approvedScope(for: profile) != scope
    let grant = ScopeGrant(sourceId: profile.sourceId, workspace: profile.workspace, origin: profile.origin, scope: scope)
    try JSONEncoder().encode(grant).write(to: scopeFile, options: .atomic)
    guard chmod(scopeFile.path, 0o600) == 0, approvedScope(for: profile) == scope else {
        throw CollectorError.message("无法保存本机采集范围。")
    }
    if changed && files.fileExists(atPath: statusFile.path) {
        try removePrivateFile(statusFile)
    }
}

private func removePrivateFile(_ file: URL) throws {
    let attributes = try files.attributesOfItem(atPath: file.path)
    guard attributes[.type] as? FileAttributeType == .typeRegular,
          (attributes[.ownerAccountID] as? NSNumber)?.uint32Value == getuid()
    else { throw CollectorError.message("本机登记文件权限不符，已停止清理。") }
    try files.removeItem(at: file)
}

func activeProfile() -> URL? {
    if files.fileExists(atPath: profileFile.path) { return profileFile }
    if files.fileExists(atPath: localProfile.path) { return localProfile }
    return nil
}

func readProfile(_ url: URL) throws -> (DeviceProfile, Data) {
    let attributes = try files.attributesOfItem(atPath: url.path)
    guard attributes[.type] as? FileAttributeType == .typeRegular,
          let size = attributes[.size] as? NSNumber, size.intValue <= 16_384 else {
        throw CollectorError.message("请选择普通的设备配置 JSON 文件。")
    }
    guard let mode = attributes[.posixPermissions] as? NSNumber, mode.intValue & 0o077 == 0,
          let owner = attributes[.ownerAccountID] as? NSNumber, owner.uint32Value == getuid() else {
        throw CollectorError.message("设备配置需要当前用户的私有文件权限。")
    }
    do {
        let data = try Data(contentsOf: url)
        let result = try JSONDecoder().decode(DeviceProfile.self, from: data)
        try result.validate()
        return (result, data)
    } catch {
        throw CollectorError.message("设备配置格式无效，请核对对应设备的配置文件。")
    }
}

func ensureDirectory(_ directory: URL) throws {
    try files.createDirectory(at: directory, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    let attributes = try files.attributesOfItem(atPath: directory.path)
    guard attributes[.type] as? FileAttributeType == .typeDirectory,
          let owner = attributes[.ownerAccountID] as? NSNumber, owner.uint32Value == getuid(),
          directory != state || (attributes[.posixPermissions] as? NSNumber)?.intValue == 0o700 else {
        throw CollectorError.message("本机应用目录权限不符。")
    }
}

func enrollProfile(from url: URL) throws -> URL {
    let (profile, data) = try readProfile(url)
    if let current = activeProfile() {
        guard try readProfile(current).0 == profile else {
            throw CollectorError.message("本机已有不同的设备登记。")
        }
        return current
    }
    try ensureDirectory(state)
    let fd = open(profileFile.path, O_WRONLY | O_CREAT | O_EXCL | O_NOFOLLOW, 0o600)
    guard fd >= 0 else { throw CollectorError.message("无法新建设备配置。") }
    defer { close(fd) }
    do {
        try FileHandle(fileDescriptor: fd, closeOnDealloc: false).write(contentsOf: data)
    } catch {
        try? files.removeItem(at: profileFile)
        throw CollectorError.message("无法保存设备配置。")
    }
    return profileFile
}

func lastStatus() -> CollectionStatus? {
    guard let attributes = try? files.attributesOfItem(atPath: statusFile.path),
          attributes[.type] as? FileAttributeType == .typeRegular,
          let size = attributes[.size] as? NSNumber, size.intValue <= 131_072,
          let data = try? Data(contentsOf: statusFile) else { return nil }
    guard let stored = try? JSONDecoder().decode(CollectionStatus.self, from: data) else { return nil }
    return CollectionStatus(attempt: stored.attempt, success: stored.success, sourceId: stored.sourceId,
                            failed: stored.failed, summary: stored.summary?.resultOnly,
                            failureCode: stored.failed ? stored.failureCode : nil)
}

func withCollectionLock<T>(_ body: () throws -> T) throws -> T {
    try ensureDirectory(state)
    let lock = open(state.appendingPathComponent("collection.lock").path, O_WRONLY | O_CREAT | O_NOFOLLOW, 0o600)
    guard lock >= 0 else { throw CollectorError.message("无法准备本机采集。") }
    defer { close(lock) }
    guard flock(lock, LOCK_EX | LOCK_NB) == 0 else {
        throw CollectorError.message("已有一轮采集正在运行。")
    }
    return try body()
}

func runCollector(_ url: URL) throws {
    try withCollectionLock {
        guard getuid() != 0, url == activeProfile() else { throw CollectorError.message("请使用已登记的当前用户设备配置。") }
        let (profile, _) = try readProfile(url)
        try collect(profile, scope: approvedScope(for: profile))
    }
}

private func collect(_ profile: DeviceProfile, scope: DiscoveryScope) throws {
    guard let binary = Bundle.main.resourceURL?.appendingPathComponent("scarlet-endpoint-agent"),
          files.isExecutableFile(atPath: binary.path) else {
        throw CollectorError.message("安装包内的采集程序不可用。")
    }
    let task = Process()
    task.executableURL = binary
    task.arguments = ["-url", profile.origin, "-ai-discovery", "-ai-discovery-summary",
                      "-ai-discovery-error-code", "-ai-discovery-home", home.path]
        + scope.arguments
        + (profile.origin.hasPrefix("http://") ? ["-local"] : [])
    task.environment = ["HOME": home.path].merging(profile.environment) { _, value in value }
    let output = Pipe()
    task.standardOutput = output
    let errors = Pipe()
    task.standardError = errors
    try task.run()
    let diagnostic = DiscoveryDiagnostic(errors.fileHandleForReading)
    let data = output.fileHandleForReading.readDataToEndOfFile()
    task.waitUntilExit()
    let failed = task.terminationStatus != 0
    let previous = lastStatus().flatMap { $0.sourceId == profile.sourceId ? $0 : nil }
    let now = Date()
    let summary = failed ? previous?.summary : (data.count <= 131_072 ? (try? JSONDecoder().decode(DiscoverySummary.self, from: data))?.resultOnly : nil)
    let result = CollectionStatus(attempt: now, success: failed ? previous?.success : now,
                                  sourceId: profile.sourceId, failed: failed, summary: summary,
                                  failureCode: failed ? diagnostic.result() : nil)
    try JSONEncoder().encode(result).write(to: statusFile, options: .atomic)
    guard chmod(statusFile.path, 0o600) == 0 else {
        throw CollectorError.message("本机报送记录权限设置失败。")
    }
    if let advice = result.failureAdvice { throw CollectorError.message(advice) }
}

func launchctl(_ arguments: [String]) -> (Int32, String) {
    let process = Process()
    process.executableURL = URL(fileURLWithPath: "/bin/launchctl")
    process.arguments = arguments
    let pipe = Pipe()
    process.standardOutput = pipe
    process.standardError = FileHandle.nullDevice
    do {
        try process.run()
        let output = pipe.fileHandleForReading.readDataToEndOfFile()
        process.waitUntilExit()
        return (process.terminationStatus, String(decoding: output, as: UTF8.self))
    } catch {
        return (1, "")
    }
}

func hasActiveSchedule(for url: URL) -> Bool {
    launchctl(["print", guiDomain + "/" + label]).0 == 0 ||
        (url == localProfile && launchctl(["print", guiDomain + "/" + priorLabel]).0 == 0)
}

func enableSchedule(for url: URL) throws {
    if url == localProfile && (files.fileExists(atPath: launchDirectory.appendingPathComponent(priorLabel + ".plist").path)
        || launchctl(["print", guiDomain + "/" + priorLabel]).0 == 0) {
        throw CollectorError.message("请先由 IT 停用旧版登录任务。")
    }
    guard let executable = Bundle.main.executableURL else { throw CollectorError.message("应用位置不可用。") }
    let program = [executable.path, "--collect", url.path]
    guard executable.path.hasPrefix(home.appendingPathComponent("Applications").path + "/") ||
          executable.path.hasPrefix("/Applications/") else {
        throw CollectorError.message("请先将应用放到应用程序文件夹，再启用登录采集。")
    }
    try ensureDirectory(launchDirectory)
    let content: [String: Any] = ["Label":label, "ProgramArguments":program, "RunAtLoad":true,
                                  "StartInterval":1800, "LimitLoadToSessionType":"Aqua"]
    let data = try PropertyListSerialization.data(fromPropertyList: content, format: .xml, options: 0)
    let exists = files.fileExists(atPath: jobFile.path)
    if exists {
        guard let prior = try? Data(contentsOf: jobFile), prior == data else {
            throw CollectorError.message("已有另一个安装位置的登录任务，请核对后再启用。")
        }
        if hasActiveSchedule(for: url) { return }
    } else {
        try data.write(to: jobFile, options: .withoutOverwriting)
    }
    if launchctl(["bootstrap", guiDomain, jobFile.path]).0 != 0 {
        if !exists { try? files.removeItem(at: jobFile) }
        throw CollectorError.message("macOS 暂时无法加载当前用户的登录采集任务。")
    }
}

func disableSchedule() throws {
    let target = guiDomain + "/" + label
    let active = launchctl(["print", target]).0 == 0
    if !active && !files.fileExists(atPath: jobFile.path) { return }
    guard let executable = Bundle.main.executableURL,
          let info = try? files.attributesOfItem(atPath: jobFile.path),
          info[.type] as? FileAttributeType == .typeRegular,
          (info[.ownerAccountID] as? NSNumber)?.uint32Value == getuid(),
          let size = info[.size] as? NSNumber, size.intValue <= 16_384,
          let data = try? Data(contentsOf: jobFile),
          let job = try? PropertyListSerialization.propertyList(from: data, format: nil) as? [String: Any],
          job["Label"] as? String == label,
          let arguments = job["ProgramArguments"] as? [String],
          [profileFile, localProfile].contains(where: { arguments == [executable.path, "--collect", $0.path] })
    else { throw CollectorError.message("无法确认登录任务属于此安装。") }
    if active && launchctl(["bootout", target]).0 != 0 {
        throw CollectorError.message("无法停用当前用户的登录任务。")
    }
    try files.removeItem(at: jobFile)
}

private struct ConsolePalette {
    let dark: Bool

    init(_ appearance: NSAppearance) {
        dark = appearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
    }

    var paper: NSColor { color(0xf2f5fa, 0x060911) }
    var surface: NSColor { color(0xffffff, 0x0f1624, lightAlpha: 0.88, darkAlpha: 0.84) }
    var surfaceSolid: NSColor { color(0xffffff, 0x0f1624) }
    var detail: NSColor { color(0xf5f8fd, 0x090f1c) }
    var line: NSColor { color(0x0f2244, 0x94aed6, lightAlpha: 0.12, darkAlpha: 0.18) }
    var lineHover: NSColor { color(0x0071e3, 0x64b5ff, lightAlpha: 0.34, darkAlpha: 0.42) }
    var specular: NSColor { color(0xffffff, 0xffffff, lightAlpha: 0.92, darkAlpha: 0.14) }
    var mastheadStart: NSColor { color(0xffffff, 0x111a2c, lightAlpha: 0.96, darkAlpha: 0.92) }
    var mastheadEnd: NSColor { color(0xeaf2ff, 0x0b1a34, lightAlpha: 0.92, darkAlpha: 0.86) }
    var accent: NSColor { color(0x0071e3, 0x64b5ff) }
    var primary: NSColor { color(0x0071e3, 0x0a84ff) }
    var teal: NSColor { color(0x0284c7, 0x5ac8fa) }
    var violet: NSColor { color(0x7c3aed, 0xbf9aff) }
    var ink: NSColor { color(0x0f172a, 0xf5f7fc) }
    var secondary: NSColor { color(0x4e5f7a, 0x98a9c4) }
    var good: NSColor { color(0x057a55, 0x34d399) }
    var goodSoft: NSColor { color(0x10b981, 0x10b981, lightAlpha: 0.12, darkAlpha: 0.18) }
    var warning: NSColor { color(0x92400e, 0xfbbf24) }
    var warningSoft: NSColor { color(0xf59e0b, 0xf59e0b, lightAlpha: 0.14, darkAlpha: 0.18) }
    var accentSoft: NSColor { color(0x0071e3, 0x0a84ff, lightAlpha: 0.11, darkAlpha: 0.18) }
    var neutralSoft: NSColor { color(0x0f2244, 0x94aed6, lightAlpha: 0.06, darkAlpha: 0.12) }

    private func color(_ light: UInt32, _ darkValue: UInt32, lightAlpha: CGFloat = 1, darkAlpha: CGFloat = 1) -> NSColor {
        let value = dark ? darkValue : light
        return NSColor(srgbRed: CGFloat(value >> 16) / 255, green: CGFloat((value >> 8) & 255) / 255,
                       blue: CGFloat(value & 255) / 255, alpha: dark ? darkAlpha : lightAlpha)
    }
}

private enum StatusTone {
    case good, scanning, warning, idle
}

private func makeSymbolView(_ name: String, pointSize: CGFloat, weight: NSFont.Weight = .semibold) -> NSImageView {
    let config = NSImage.SymbolConfiguration(pointSize: pointSize, weight: weight)
    let image = NSImage(systemSymbolName: name, accessibilityDescription: nil)?.withSymbolConfiguration(config)
    let view = NSImageView()
    view.image = image
    view.symbolConfiguration = config
    view.imageScaling = .scaleProportionallyDown
    return view
}

private final class SecurityRadarBadge: NSView {
    private let outerRing = CAShapeLayer()
    private let innerRing = CAShapeLayer()
    private let sweepLayer = CAShapeLayer()
    private let glowLayer = CALayer()
    private let iconView = makeSymbolView("shield.lefthalf.filled.badge.checkmark", pointSize: 22, weight: .medium)
    private var tone: StatusTone = .idle

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
        translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            widthAnchor.constraint(equalToConstant: 66),
            heightAnchor.constraint(equalToConstant: 66),
        ])

        glowLayer.cornerRadius = 33
        layer?.addSublayer(glowLayer)

        outerRing.fillColor = NSColor.clear.cgColor
        outerRing.lineWidth = 1.25
        outerRing.lineDashPattern = [3, 4]
        layer?.addSublayer(outerRing)

        innerRing.fillColor = NSColor.clear.cgColor
        innerRing.lineWidth = 1.2
        layer?.addSublayer(innerRing)

        sweepLayer.fillColor = NSColor.clear.cgColor
        sweepLayer.lineWidth = 2.2
        sweepLayer.lineCap = .round
        layer?.addSublayer(sweepLayer)

        iconView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(iconView)
        NSLayoutConstraint.activate([
            iconView.centerXAnchor.constraint(equalTo: centerXAnchor),
            iconView.centerYAnchor.constraint(equalTo: centerYAnchor),
        ])
        applyAppearance()
        updateMotion()
    }

    required init?(coder: NSCoder) { nil }

    func update(tone: StatusTone) {
        self.tone = tone
        let symbolName = switch tone {
        case .good: "checkmark.shield.fill"
        case .scanning: "shield.lefthalf.filled"
        case .warning: "exclamationmark.shield.fill"
        case .idle: "shield"
        }
        let config = NSImage.SymbolConfiguration(pointSize: 22, weight: .medium)
        iconView.image = NSImage(systemSymbolName: symbolName, accessibilityDescription: nil)?.withSymbolConfiguration(config)
        applyAppearance()
        updateMotion()
    }

    override func layout() {
        super.layout()
        let center = CGPoint(x: bounds.midX, y: bounds.midY)
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        glowLayer.frame = bounds.insetBy(dx: 8, dy: 8)
        glowLayer.cornerRadius = glowLayer.bounds.width / 2

        outerRing.frame = bounds
        outerRing.path = CGPath(ellipseIn: bounds.insetBy(dx: 3, dy: 3), transform: nil)

        innerRing.frame = bounds
        innerRing.path = CGPath(ellipseIn: bounds.insetBy(dx: 12, dy: 12), transform: nil)

        sweepLayer.frame = bounds
        let arc = CGMutablePath()
        arc.addArc(center: center, radius: bounds.width / 2 - 3, startAngle: 0, endAngle: .pi * 0.55, clockwise: false)
        sweepLayer.path = arc
        CATransaction.commit()
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyAppearance()
    }

    private func applyAppearance() {
        let palette = ConsolePalette(effectiveAppearance)
        let accentColor: NSColor = switch tone {
        case .good: palette.good
        case .scanning: palette.teal
        case .warning: palette.warning
        case .idle: palette.accent
        }
        glowLayer.backgroundColor = accentColor.withAlphaComponent(palette.dark ? 0.16 : 0.11).cgColor
        outerRing.strokeColor = accentColor.withAlphaComponent(palette.dark ? 0.45 : 0.36).cgColor
        innerRing.strokeColor = accentColor.withAlphaComponent(palette.dark ? 0.32 : 0.25).cgColor
        sweepLayer.strokeColor = accentColor.withAlphaComponent(tone == .scanning ? 0.95 : 0.72).cgColor
        iconView.contentTintColor = accentColor
    }

    private func updateMotion() {
        sweepLayer.removeAnimation(forKey: "radar-rotate")
        guard !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion else { return }
        let anim = CABasicAnimation(keyPath: "transform.rotation.z")
        anim.fromValue = 0
        anim.toValue = -CGFloat.pi * 2
        anim.duration = tone == .scanning ? 1.4 : 7.5
        anim.repeatCount = .infinity
        sweepLayer.add(anim, forKey: "radar-rotate")
    }
}

private final class StatusPillView: NSView {
    private let dot = CALayer()
    private let label = NSTextField(labelWithString: "")
    private var tone: StatusTone = .idle

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        wantsLayer = true
        layer?.cornerRadius = 11
        layer?.cornerCurve = .continuous
        layer?.borderWidth = 1

        let dotHost = NSView()
        dotHost.wantsLayer = true
        dotHost.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            dotHost.widthAnchor.constraint(equalToConstant: 8),
            dotHost.heightAnchor.constraint(equalToConstant: 8),
        ])
        dot.frame = CGRect(x: 0, y: 0, width: 8, height: 8)
        dot.cornerRadius = 4
        dotHost.layer?.addSublayer(dot)

        label.font = .systemFont(ofSize: 11.5, weight: .semibold)
        label.lineBreakMode = .byTruncatingTail

        let row = NSStackView(views: [dotHost, label])
        row.orientation = .horizontal
        row.alignment = .centerY
        row.spacing = 6
        row.edgeInsets = NSEdgeInsets(top: 4, left: 10, bottom: 4, right: 11)
        row.translatesAutoresizingMaskIntoConstraints = false
        addSubview(row)
        NSLayoutConstraint.activate([
            row.topAnchor.constraint(equalTo: topAnchor),
            row.leadingAnchor.constraint(equalTo: leadingAnchor),
            row.trailingAnchor.constraint(equalTo: trailingAnchor),
            row.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        applyAppearance()
    }

    required init?(coder: NSCoder) { nil }

    func update(text: String, tone: StatusTone) {
        label.stringValue = text
        self.tone = tone
        applyAppearance()
        dot.removeAnimation(forKey: "pulse")
        if tone == .scanning, !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
            let pulse = CABasicAnimation(keyPath: "opacity")
            pulse.fromValue = 1.0
            pulse.toValue = 0.28
            pulse.duration = 0.75
            pulse.autoreverses = true
            pulse.repeatCount = .infinity
            dot.add(pulse, forKey: "pulse")
        }
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyAppearance()
    }

    private func applyAppearance() {
        let palette = ConsolePalette(effectiveAppearance)
        let (fg, bg): (NSColor, NSColor) = switch tone {
        case .good: (palette.good, palette.goodSoft)
        case .scanning: (palette.teal, palette.accentSoft)
        case .warning: (palette.warning, palette.warningSoft)
        case .idle: (palette.secondary, palette.neutralSoft)
        }
        label.textColor = fg
        dot.backgroundColor = fg.cgColor
        layer?.backgroundColor = bg.cgColor
        layer?.borderColor = fg.withAlphaComponent(palette.dark ? 0.34 : 0.25).cgColor
    }
}

private final class ConsoleCard: NSView {
    let hero: Bool
    let interactive: Bool
    private let art = CALayer()
    private let maskGradient = CAGradientLayer()
    private let heroGradient = CAGradientLayer()
    private let topSpecular = CAGradientLayer()
    private var hovered = false
    private var tracking: NSTrackingArea?
    private lazy var images = ["light", "dark"].map {
        Bundle.main.url(forResource: "hero-" + $0, withExtension: "webp").flatMap { NSImage(contentsOf: $0) }
    }

    init(hero: Bool = false, interactive: Bool = false, radius: CGFloat = 15, stack: NSStackView) {
        self.hero = hero
        self.interactive = interactive
        super.init(frame: .zero)
        wantsLayer = true
        layer?.cornerRadius = radius
        layer?.cornerCurve = .continuous
        layer?.borderWidth = 1
        layer?.masksToBounds = true
        if hero {
            heroGradient.startPoint = CGPoint(x: 0.05, y: 0.0)
            heroGradient.endPoint = CGPoint(x: 1, y: 1)
            layer?.addSublayer(heroGradient)
            maskGradient.colors = [NSColor.clear.cgColor, NSColor.white.withAlphaComponent(0.65).cgColor, NSColor.clear.cgColor]
            maskGradient.locations = [0, 0.55, 1]
            maskGradient.startPoint = CGPoint(x: 0, y: 0.5)
            maskGradient.endPoint = CGPoint(x: 1, y: 0.5)
            art.mask = maskGradient
            art.contentsGravity = .resizeAspectFill
            art.opacity = 0.52
            layer?.addSublayer(art)
        }
        topSpecular.startPoint = CGPoint(x: 0, y: 0.5)
        topSpecular.endPoint = CGPoint(x: 1, y: 0.5)
        layer?.addSublayer(topSpecular)

        addSubview(stack)
        stack.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            stack.topAnchor.constraint(equalTo: topAnchor), stack.leadingAnchor.constraint(equalTo: leadingAnchor),
            stack.trailingAnchor.constraint(equalTo: trailingAnchor), stack.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        applyAppearance()
    }

    required init?(coder: NSCoder) { nil }

    override func updateTrackingAreas() {
        super.updateTrackingAreas()
        if let existing = tracking { removeTrackingArea(existing) }
        guard interactive else { return }
        let area = NSTrackingArea(rect: bounds, options: [.mouseEnteredAndExited, .activeInKeyWindow, .inVisibleRect], owner: self, userInfo: nil)
        addTrackingArea(area)
        tracking = area
    }

    override func mouseEntered(with event: NSEvent) {
        hovered = true
        applyAppearance()
    }

    override func mouseExited(with event: NSEvent) {
        hovered = false
        applyAppearance()
    }

    override func layout() {
        super.layout()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        topSpecular.frame = CGRect(x: 18, y: bounds.height - 1.5, width: max(0, bounds.width - 36), height: 1.5)
        if hero {
            heroGradient.frame = bounds
            let width = min(bounds.width * 0.45, 310)
            art.frame = CGRect(x: bounds.width - width, y: 0, width: width, height: bounds.height)
            maskGradient.frame = art.bounds
        }
        CATransaction.commit()
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyAppearance()
    }

    private func applyAppearance() {
        let palette = ConsolePalette(effectiveAppearance)
        layer?.backgroundColor = palette.surface.cgColor
        layer?.borderColor = (hovered ? palette.lineHover : palette.line).cgColor
        if hero {
            heroGradient.colors = [palette.mastheadStart.cgColor, palette.mastheadEnd.cgColor]
            heroGradient.locations = [0, 1]
            art.contents = images[palette.dark ? 1 : 0]?.cgImage(forProposedRect: nil, context: nil, hints: nil)
            topSpecular.colors = [
                NSColor.clear.cgColor,
                palette.accent.withAlphaComponent(palette.dark ? 0.72 : 0.48).cgColor,
                palette.violet.withAlphaComponent(palette.dark ? 0.52 : 0.32).cgColor,
                NSColor.clear.cgColor,
            ]
        } else {
            topSpecular.colors = [
                NSColor.clear.cgColor,
                palette.specular.cgColor,
                NSColor.clear.cgColor,
            ]
        }
    }
}

private final class BentoMetricCard: NSView {
    private let card: ConsoleCard
    private let iconBadge = NSView()
    private let iconView: NSImageView
    private let titleLabel = NSTextField(labelWithString: "")
    private let valueLabel = NSTextField(labelWithString: "—")
    private let subtitleLabel = NSTextField(wrappingLabelWithString: "")
    private let accentKind: String

    init(title: String, symbol: String, accentKind: String) {
        self.accentKind = accentKind
        self.iconView = makeSymbolView(symbol, pointSize: 13, weight: .semibold)
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = 6
        stack.edgeInsets = NSEdgeInsets(top: 13, left: 14, bottom: 13, right: 14)

        iconBadge.wantsLayer = true
        iconBadge.layer?.cornerRadius = 8
        iconBadge.layer?.cornerCurve = .continuous
        iconBadge.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            iconBadge.widthAnchor.constraint(equalToConstant: 26),
            iconBadge.heightAnchor.constraint(equalToConstant: 26),
        ])
        iconView.translatesAutoresizingMaskIntoConstraints = false
        iconBadge.addSubview(iconView)
        NSLayoutConstraint.activate([
            iconView.centerXAnchor.constraint(equalTo: iconBadge.centerXAnchor),
            iconView.centerYAnchor.constraint(equalTo: iconBadge.centerYAnchor),
        ])

        titleLabel.stringValue = title
        titleLabel.font = .systemFont(ofSize: 12, weight: .medium)
        let headerRow = NSStackView(views: [iconBadge, titleLabel])
        headerRow.orientation = .horizontal
        headerRow.alignment = .centerY
        headerRow.spacing = 8

        valueLabel.font = .monospacedDigitSystemFont(ofSize: 22, weight: .bold)
        valueLabel.lineBreakMode = .byTruncatingTail

        subtitleLabel.font = .systemFont(ofSize: 11, weight: .regular)
        subtitleLabel.maximumNumberOfLines = 1
        subtitleLabel.lineBreakMode = .byTruncatingTail

        stack.addArrangedSubview(headerRow)
        stack.addArrangedSubview(valueLabel)
        stack.addArrangedSubview(subtitleLabel)
        for v in [headerRow, valueLabel, subtitleLabel] {
            v.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -28).isActive = true
        }

        card = ConsoleCard(interactive: true, radius: 14, stack: stack)
        super.init(frame: .zero)
        addSubview(card)
        card.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            card.topAnchor.constraint(equalTo: topAnchor),
            card.leadingAnchor.constraint(equalTo: leadingAnchor),
            card.trailingAnchor.constraint(equalTo: trailingAnchor),
            card.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        applyAppearance()
    }

    required init?(coder: NSCoder) { nil }

    func update(value: String, subtitle: String, compactValue: Bool = false) {
        valueLabel.font = .monospacedDigitSystemFont(ofSize: compactValue ? 16 : 22, weight: .bold)
        valueLabel.stringValue = value
        subtitleLabel.stringValue = subtitle
        applyAppearance()
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyAppearance()
    }

    private func applyAppearance() {
        let palette = ConsolePalette(effectiveAppearance)
        let tint: NSColor = switch accentKind {
        case "teal": palette.teal
        case "violet": palette.violet
        case "good": palette.good
        default: palette.accent
        }
        iconBadge.layer?.backgroundColor = tint.withAlphaComponent(palette.dark ? 0.16 : 0.11).cgColor
        iconView.contentTintColor = tint
        titleLabel.textColor = palette.secondary
        valueLabel.textColor = palette.ink
        subtitleLabel.textColor = palette.secondary
    }
}

private final class ConsoleCanvas: NSVisualEffectView {
    var appearanceChanged: (() -> Void)?
    private let atmosphericLayer = CAGradientLayer()

    override init(frame frameRect: NSRect) {
        super.init(frame: frameRect)
        material = .underWindowBackground
        blendingMode = .behindWindow
        state = .followsWindowActiveState
        wantsLayer = true
        atmosphericLayer.startPoint = CGPoint(x: 0, y: 1)
        atmosphericLayer.endPoint = CGPoint(x: 1, y: 0)
        layer?.addSublayer(atmosphericLayer)
        applyBackdrop()
    }

    required init?(coder: NSCoder) { nil }

    override func layout() {
        super.layout()
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        atmosphericLayer.frame = bounds
        CATransaction.commit()
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyBackdrop()
        appearanceChanged?()
    }

    private func applyBackdrop() {
        let palette = ConsolePalette(effectiveAppearance)
        if palette.dark {
            atmosphericLayer.colors = [
                NSColor(srgbRed: 0.03, green: 0.06, blue: 0.13, alpha: 0.86).cgColor,
                NSColor(srgbRed: 0.02, green: 0.035, blue: 0.07, alpha: 0.90).cgColor,
                NSColor(srgbRed: 0.06, green: 0.04, blue: 0.12, alpha: 0.86).cgColor,
            ]
        } else {
            atmosphericLayer.colors = [
                NSColor(srgbRed: 0.93, green: 0.96, blue: 1.0, alpha: 0.84).cgColor,
                NSColor(srgbRed: 0.95, green: 0.965, blue: 0.985, alpha: 0.88).cgColor,
                NSColor(srgbRed: 0.95, green: 0.94, blue: 0.99, alpha: 0.84).cgColor,
            ]
        }
    }
}

private func makeLabel(_ text: String, size: CGFloat = 13, weight: NSFont.Weight = .regular) -> NSTextField {
    let label = NSTextField(wrappingLabelWithString: text)
    label.font = .systemFont(ofSize: size, weight: weight)
    return label
}

final class CollectorWindow: NSObject, NSApplicationDelegate {
    private let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 700, height: 730),
                                  styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView],
                                  backing: .buffered, defer: false)
    private let canvas = ConsoleCanvas()
    private let radarBadge = SecurityRadarBadge()
    private let statusPill = StatusPillView()
    private let scheduleLabel = makeLabel("", size: 12)
    private let timeLabel = makeLabel("", size: 11.5)
    private let feedback = makeLabel("", size: 12)
    private let toolsMetric = BentoMetricCard(title: "运行中 AI 工具", symbol: "cpu", accentKind: "accent")
    private let skillsMetric = BentoMetricCard(title: "已发现 Skills", symbol: "square.stack.3d.up.fill", accentKind: "violet")
    private let scheduleMetric = BentoMetricCard(title: "定时巡检", symbol: "clock.arrow.circlepath", accentKind: "teal")
    private let categories = NSSegmentedControl(labels: ["AI 工具", "Skills", "应用与模型"], trackingMode: .selectOne, target: nil, action: nil)
    private let details = NSTextView.scrollableTextView()
    private let spinner = NSProgressIndicator()
    private var mutedLabels: [NSTextField] = []
    private var headings: [NSTextField] = []
    private var symbolIcons: [NSImageView] = []
    private var collectButton: NSButton!
    private var busy = false
    private var timer: Timer?
    private var renderedPreview: String?

    func applicationDidFinishLaunching(_ notification: Notification) {
        let content = makeStack(spacing: 14, horizontal: 20, vertical: 18)
        content.edgeInsets = NSEdgeInsets(top: 38, left: 20, bottom: 18, right: 20)

        // 1. Flagship AI Security Hero Card
        let heroCopy = makeStack(spacing: 6, horizontal: 0, vertical: 0)
        heroCopy.addArrangedSubview(statusPill)
        let title = makeLabel("这台电脑的 AI 采集", size: 23, weight: .bold)
        let purpose = makeLabel("公司安全团队通过此应用盘点本机 AI 工具、Skills 和经授权的模型线索。", size: 12.5)
        for label in [title, purpose] {
            heroCopy.addArrangedSubview(label)
            label.widthAnchor.constraint(equalTo: heroCopy.widthAnchor).isActive = true
        }
        headings.append(title)
        mutedLabels.append(purpose)

        let heroTopRow = NSStackView(views: [heroCopy, radarBadge])
        heroTopRow.orientation = .horizontal
        heroTopRow.alignment = .centerY
        heroTopRow.spacing = 16
        heroCopy.setContentHuggingPriority(.defaultLow, for: .horizontal)

        let heroMetaRow = NSStackView(views: [scheduleLabel, timeLabel])
        heroMetaRow.orientation = .vertical
        heroMetaRow.alignment = .leading
        heroMetaRow.spacing = 3
        mutedLabels += [scheduleLabel, timeLabel]

        let masthead = makeStack(spacing: 12, horizontal: 20, vertical: 18)
        add(heroTopRow, to: masthead)
        add(heroMetaRow, to: masthead)
        add(ConsoleCard(hero: true, radius: 18, stack: masthead), to: content)

        // 2. Bento Telemetry Strip (3 equal cards)
        let metricsRow = NSStackView(views: [toolsMetric, skillsMetric, scheduleMetric])
        metricsRow.orientation = .horizontal
        metricsRow.distribution = .fillEqually
        metricsRow.spacing = 12
        add(metricsRow, to: content)

        // 3. Interactive Segmented Report Explorer
        let report = makeStack(spacing: 11, horizontal: 18, vertical: 15)
        let reportIcon = makeSymbolView("doc.text.magnifyingglass", pointSize: 14, weight: .semibold)
        symbolIcons.append(reportIcon)
        let reportHeading = makeLabel("最近一次成功报送的明细", size: 14, weight: .semibold)
        headings.append(reportHeading)

        categories.selectedSegment = 0
        categories.segmentStyle = .rounded
        categories.setAccessibilityLabel("报送明细类别")
        categories.target = self
        categories.action = #selector(categoryChanged)
        categories.setContentHuggingPriority(.required, for: .horizontal)

        let reportHeaderLeft = NSStackView(views: [reportIcon, reportHeading])
        reportHeaderLeft.orientation = .horizontal
        reportHeaderLeft.alignment = .centerY
        reportHeaderLeft.spacing = 7
        let reportHeader = NSStackView(views: [reportHeaderLeft, NSView(), categories])
        reportHeader.orientation = .horizontal
        reportHeader.alignment = .centerY
        add(reportHeader, to: report)

        if let snapshot = details.documentView as? NSTextView {
            snapshot.isEditable = false
            snapshot.isSelectable = true
            snapshot.textContainerInset = NSSize(width: 14, height: 12)
            snapshot.setAccessibilityLabel("最近一次成功报送的明细")
        }
        details.borderType = .noBorder
        details.autohidesScrollers = true
        details.wantsLayer = true
        details.layer?.cornerRadius = 11
        details.layer?.cornerCurve = .continuous
        details.layer?.borderWidth = 1
        details.layer?.masksToBounds = true
        details.heightAnchor.constraint(greaterThanOrEqualToConstant: 150).isActive = true
        details.setContentHuggingPriority(.defaultLow, for: .vertical)
        details.setContentCompressionResistancePriority(.defaultLow, for: .vertical)
        add(details, to: report)
        let reportCard = ConsoleCard(radius: 16, stack: report)
        reportCard.setContentHuggingPriority(.defaultLow, for: .vertical)
        add(reportCard, to: content)

        // 4. Privacy & Trust Boundary Card
        let privacy = makeStack(spacing: 7, horizontal: 18, vertical: 14)
        let privacyIcon = makeSymbolView("lock.shield.fill", pointSize: 14, weight: .semibold)
        symbolIcons.append(privacyIcon)
        let privacyHeading = makeLabel("报送范围与隐私边界", size: 14, weight: .semibold)
        headings.append(privacyHeading)
        let privacyHeader = NSStackView(views: [privacyIcon, privacyHeading])
        privacyHeader.orientation = .horizontal
        privacyHeader.alignment = .centerY
        privacyHeader.spacing = 7
        add(privacyHeader, to: privacy)
        for text in [
            "报送工具名称、Skill 代号、所属工具、时间、系统、检查覆盖和本机代号。",
            "扩展盘点包含应用、扩展和模型特征，另行授权后才检查默认模型及服务商。",
            "不报送对话、提示词、密钥、文件路径或进程参数。如有疑问，请联系公司 IT。",
        ] {
            let label = makeLabel(text, size: 12)
            mutedLabels.append(label)
            add(label, to: privacy)
        }
        add(ConsoleCard(radius: 16, stack: privacy), to: content)

        // 5. Tactile Apple Action Bar
        collectButton = NSButton(title: " 立即检查并报送", target: self, action: #selector(collectPressed))
        collectButton.image = NSImage(systemSymbolName: "arrow.triangle.2.circlepath", accessibilityDescription: nil)
        collectButton.imagePosition = .imageLeading
        collectButton.bezelStyle = .rounded
        collectButton.controlSize = .large
        collectButton.keyEquivalent = "\r"

        spinner.style = .spinning
        spinner.controlSize = .small
        spinner.isDisplayedWhenStopped = false

        let actions = NSStackView(views: [collectButton, spinner, feedback])
        actions.orientation = .horizontal
        actions.alignment = .centerY
        actions.spacing = 10
        collectButton.setContentHuggingPriority(.required, for: .horizontal)
        collectButton.setContentCompressionResistancePriority(.required, for: .horizontal)
        feedback.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        feedback.setContentHuggingPriority(.defaultLow, for: .horizontal)
        mutedLabels.append(feedback)
        add(actions, to: content)

        canvas.addSubview(content)
        content.translatesAutoresizingMaskIntoConstraints = false
        NSLayoutConstraint.activate([
            content.topAnchor.constraint(equalTo: canvas.topAnchor),
            content.leadingAnchor.constraint(equalTo: canvas.leadingAnchor),
            content.trailingAnchor.constraint(equalTo: canvas.trailingAnchor),
            content.bottomAnchor.constraint(equalTo: canvas.bottomAnchor),
        ])

        window.title = "赤翎端侧采集"
        window.titleVisibility = .hidden
        window.titlebarAppearsTransparent = true
        window.isMovableByWindowBackground = true
        window.contentMinSize = NSSize(width: 610, height: 680)
        window.contentView = canvas
        canvas.appearanceChanged = { [weak self] in
            self?.renderedPreview = nil
            self?.refresh()
        }
        window.center()
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        refresh()
        timer = Timer.scheduledTimer(withTimeInterval: 10, repeats: true) { [weak self] _ in self?.refresh() }
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    private func makeStack(spacing: CGFloat, horizontal: CGFloat, vertical: CGFloat) -> NSStackView {
        let stack = NSStackView()
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.spacing = spacing
        stack.edgeInsets = NSEdgeInsets(top: vertical, left: horizontal, bottom: vertical, right: horizontal)
        return stack
    }

    private func add(_ view: NSView, to stack: NSStackView) {
        stack.addArrangedSubview(view)
        view.widthAnchor.constraint(equalTo: stack.widthAnchor, constant: -stack.edgeInsets.left - stack.edgeInsets.right).isActive = true
    }

    private func time(_ date: Date) -> String {
        DateFormatter.localizedString(from: date, dateStyle: .medium, timeStyle: .medium)
    }

    private func displaySummary(_ status: CollectionStatus?, palette: ConsolePalette) {
        guard let view = details.documentView as? NSTextView else { return }
        var sections = [(heading: "", body: "等待本机完成首次报送。")]
        categories.isEnabled = status?.summary != nil
        if let summary = status?.summary {
            categories.setLabel("AI 工具 (\(summary.tools.count))", forSegment: 0)
            categories.setLabel("Skills (\(summary.skills.count))", forSegment: 1)
            if categories.selectedSegment == 0 {
                let tools = summary.tools.map { "• " + (toolLabels[$0] ?? $0) }.joined(separator: "\n")
                let complete = summary.processScan == "complete"
                let emptyText = complete ? "未识别到正在运行的受支持 AI 工具。" : "没有可显示的工具名称。"
                sections = [(heading: "运行中的 AI 工具 · \(summary.tools.count) 项", body: tools.isEmpty ? emptyText : tools)]
                if !complete { sections.append((heading: "检查范围", body: "运行中工具的检查范围不完整。")) }
            } else if categories.selectedSegment == 2 {
                if let assets = summary.assets {
                    sections = [("应用和扩展 \(assets.agents.count) 项 · 模型线索 \(assets.models.count) 项",
                                 "目录与配置只能说明存在相关线索，无法确认实际使用。")]
                    for scan in assets.scans {
                        let title = (sourceLabels[scan.source] ?? "") + " · " + (coverageLabels[scan.status] ?? "")
                        let agents = assets.agents.filter { $0.source == scan.source }.map { "• " + (toolLabels[$0.id] ?? "") }
                        let models = assets.models.filter { $0.source == scan.source }.map { "• " + $0.displayText }
                        let lines = agents + models
                        sections.append((title, lines.isEmpty ? (scan.status == "complete" ? "未发现匹配项。" : "暂无可显示的结果。") : lines.joined(separator: "\n")))
                    }
                } else {
                    sections = [("", "最近一次成功报送未包含扩展盘点。")]
                }
            } else {
                let byRuntime = Dictionary(grouping: summary.skills, by: \.runtime)
                let incomplete = summary.skillScans.filter { $0.status != "complete" }
                sections = byRuntime.keys.sorted().compactMap { runtime in
                    guard let skills = byRuntime[runtime] else { return nil }
                    return ((runtimeLabels[runtime] ?? runtime) + " · \(skills.count) 项",
                            skills.map { "• " + $0.name }.joined(separator: "\n"))
                }
                if sections.isEmpty {
                    sections = [("", incomplete.isEmpty ? "在检查范围内未发现 Skills。" : "没有可显示的 Skills 名称。")]
                }
                if !incomplete.isEmpty {
                    sections.append((heading: "检查范围", body: incomplete.map {
                        (runtimeLabels[$0.runtime] ?? $0.runtime) + ($0.status == "partial" ? "：仅完成部分检查" : "：未能检查")
                    }.joined(separator: "\n")))
                }
            }
        } else {
            categories.setLabel("AI 工具", forSegment: 0)
            categories.setLabel("Skills", forSegment: 1)
            if status?.success != nil {
                sections = [(heading: "", body: "这条报送记录暂无本机明细。下一次成功报送后会在此显示。")]
            }
        }
        let text = sections.map { $0.heading + "\n" + $0.body }.joined(separator: "\n\n")
        guard renderedPreview != text else { return }
        renderedPreview = text
        let content = NSMutableAttributedString()
        let paragraph = NSMutableParagraphStyle()
        paragraph.lineSpacing = 4.5
        for (index, section) in sections.enumerated() {
            if !section.heading.isEmpty {
                content.append(NSAttributedString(string: section.heading + "\n", attributes: [
                    .font: NSFont.systemFont(ofSize: 12, weight: .semibold),
                    .foregroundColor: palette.accent, .paragraphStyle: paragraph,
                ]))
            }
            let separator = index == sections.count - 1 ? "" : "\n\n"
            content.append(NSAttributedString(string: section.body + separator, attributes: [
                .font: NSFont.systemFont(ofSize: 12.5), .foregroundColor: palette.ink, .paragraphStyle: paragraph,
            ]))
        }
        view.textStorage?.setAttributedString(content)
        view.scrollToBeginningOfDocument(nil)
    }

    private func refresh() {
        let url = activeProfile()
        let profile = url.flatMap { try? readProfile($0).0 }
        let active = profile != nil && url.map(hasActiveSchedule) == true
        let status = lastStatus().flatMap { $0.sourceId == profile?.sourceId ? $0 : nil }
        let palette = ConsolePalette(canvas.effectiveAppearance)

        window.backgroundColor = palette.paper
        headings.forEach { $0.textColor = palette.ink }
        mutedLabels.forEach { $0.textColor = palette.secondary }
        symbolIcons.forEach { $0.contentTintColor = palette.accent }
        collectButton.bezelColor = palette.primary

        details.backgroundColor = palette.detail
        (details.documentView as? NSTextView)?.backgroundColor = palette.detail
        details.layer?.borderColor = palette.line.cgColor

        let (stateText, tone): (String, StatusTone) = if busy { ("正在检查并报送…", .scanning) }
            else if profile == nil { ("这台电脑尚未完成启用", .idle) }
            else if status?.failed == true { ("上一次报送未成功", .warning) }
            else if status?.success != nil { ("最近一次报送成功", .good) }
            else { ("等待本机报送结果", .idle) }
        statusPill.update(text: stateText, tone: tone)
        radarBadge.update(tone: tone)

        let schedule = if active { "定时检查已启用 · 登录时及每 30 分钟" }
            else if profile == nil { "如需启用，请联系公司 IT。" }
            else { "定时检查尚未启用" }
        scheduleLabel.stringValue = schedule + (profile.map { " · " + approvedScope(for: $0).label } ?? "")

        var times: [String] = []
        if let last = status?.success { times.append("上次成功  " + time(last)) }
        if let status, status.failed { times.append("最近失败  " + time(status.attempt)) }
        timeLabel.stringValue = times.isEmpty ? "本机暂无成功报送时间" : times.joined(separator: "    ")

        if let summary = status?.summary {
            let processLabel = switch summary.processScan {
            case "complete": "进程扫描完整"
            case "partial": "进程扫描部分完成"
            default: "进程扫描不可用"
            }
            toolsMetric.update(value: "\(summary.tools.count)", subtitle: processLabel)
            let runtimeCount = Set(summary.skills.map(\.runtime)).count
            skillsMetric.update(value: "\(summary.skills.count)", subtitle: runtimeCount > 0 ? "覆盖 \(runtimeCount) 个运行环境" : "暂无本地 Skill")
        } else {
            toolsMetric.update(value: "—", subtitle: "等待首次报送")
            skillsMetric.update(value: "—", subtitle: "等待首次报送")
        }

        if active {
            scheduleMetric.update(value: "每 30 分钟", subtitle: "登录自动巡检已开启", compactValue: true)
        } else if profile == nil {
            scheduleMetric.update(value: "待开通", subtitle: "请联系公司 IT", compactValue: true)
        } else {
            scheduleMetric.update(value: "未启用", subtitle: "仅手动检查报送", compactValue: true)
        }

        if busy { spinner.startAnimation(nil) } else { spinner.stopAnimation(nil) }
        if !busy { feedback.stringValue = status?.failureAdvice ?? "" }
        collectButton.isEnabled = !busy && profile != nil
        displaySummary(status, palette: palette)
    }

    @objc private func categoryChanged() { refresh() }

    @objc private func collectPressed() {
        guard !busy, let url = activeProfile() else { return }
        busy = true
        feedback.stringValue = "正在按本机授权范围检查…"
        refresh()
        DispatchQueue.global(qos: .utility).async { [weak self] in
            let message: String
            do { try runCollector(url); message = "报送已完成。" }
            catch let CollectorError.message(advice) { message = advice }
            catch { message = DiscoveryFailure.setup.advice }
            DispatchQueue.main.async {
                self?.busy = false
                self?.refresh()
                self?.feedback.stringValue = message
            }
        }
    }
}

func manageDiscovery(_ arguments: [String]) throws {
    guard getuid() != 0 else { throw CollectorError.message("请在设备用户的登录会话内操作。") }
    switch arguments {
    case ["--status"]:
        guard let url = activeProfile(), let profile = try? readProfile(url).0 else { exit(2) }
        let status = lastStatus().flatMap { $0.sourceId == profile.sourceId ? $0 : nil }
        let result = status.map { $0.failed ? "failed" : "accepted" } ?? "pending"
        let last = status?.success.map { ISO8601DateFormatter().string(from: $0) } ?? "none"
        let failure = status?.failed == true ? (status?.failureCode ?? .unknown).rawValue : "none"
        print("source=\(profile.sourceId) schedule=\(hasActiveSchedule(for: url) ? "active" : "inactive") scope=\(approvedScope(for: profile).rawValue) result=\(result) lastSuccess=\(last) failure=\(failure)")
    case ["--disable-schedule"], ["--remove-enrollment"]:
        try withCollectionLock {
            if launchctl(["print", guiDomain + "/" + priorLabel]).0 == 0 ||
                files.fileExists(atPath: launchDirectory.appendingPathComponent(priorLabel + ".plist").path) {
                throw CollectorError.message("请先由 IT 停用旧版登录任务。")
            }
            try disableSchedule()
            if arguments == ["--remove-enrollment"] {
                guard activeProfile() != localProfile else { throw CollectorError.message("旧版本机登记请由 IT 单独移除。") }
                for file in [scopeFile, profileFile, statusFile] where files.fileExists(atPath: file.path) {
                    try removePrivateFile(file)
                }
            }
        }
        print(arguments == ["--remove-enrollment"] ? "本机登记和报送记录已移除。" : "自动检查已停用，仍可手动报送。")
    case ["--enable-schedule"]:
        guard let url = activeProfile() else { throw CollectorError.message("本机尚未登记。") }
        _ = try readProfile(url)
        try enableSchedule(for: url)
        print("自动检查已启用。")
    default:
        if arguments.first == "--collect", arguments.count == 2 {
            try runCollector(URL(fileURLWithPath: arguments[1]))
            return
        }
        let enrolling = arguments.first == "--enroll" && arguments.count >= 2
        guard enrolling || arguments.first == "--set-scope",
              let scope = DiscoveryScope(flags: Array(arguments.dropFirst(enrolling ? 2 : 1))) else {
            throw CollectorError.message("请使用 --enroll <登记文件> 或 --set-scope，可依次添加 --assets 和 --model-settings。")
        }
        let url = try withCollectionLock {
            let url = try enrolling ? enrollProfile(from: URL(fileURLWithPath: arguments[1])) : activeProfile()
            guard let url else { throw CollectorError.message("本机尚未登记。") }
            let profile = try readProfile(url).0
            try setScope(scope, for: profile)
            return url
        }
        if enrolling { try enableSchedule(for: url) }
        print("本机采集范围已保存 · " + scope.label)
    }
}

let arguments = Array(CommandLine.arguments.dropFirst())
if arguments.first?.hasPrefix("--") == true {
    do { try manageDiscovery(arguments); exit(0) }
    catch {
        if arguments.first != "--collect" {
            let message = (error as? CollectorError)?.errorDescription ?? "未能完成设备管理操作，请联系公司 IT。"
            FileHandle.standardError.write(Data((message + "\n").utf8))
        }
        exit(1)
    }
}

let app = NSApplication.shared
let controller = CollectorWindow()
app.delegate = controller
app.setActivationPolicy(.regular)
app.run()
