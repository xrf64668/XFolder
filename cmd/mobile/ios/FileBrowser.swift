import Darwin
import Foundation
import Observation

struct BrowserItem: Identifiable, Hashable {
    let url: URL
    let isDirectory: Bool
    let size: Int?
    var id: URL { url }
    var name: String { url.lastPathComponent }
}

enum FileBrowserError: LocalizedError {
    case invalidName
    case duplicate(URL)
    case outsideFolder
    case changedFile

    var errorDescription: String? {
        switch self {
        case .invalidName: "请输入单个有效名称。"
        case .duplicate(let url): "目标已存在：\(url.lastPathComponent)"
        case .outsideFolder: "目录超出已授权位置。"
        case .changedFile: "文件已变化，请刷新后重试。"
        }
    }
}

private final class ScopedFolder {
    let url: URL

    init?(_ url: URL) {
        guard url.startAccessingSecurityScopedResource() else { return nil }
        self.url = url
    }

    deinit { url.stopAccessingSecurityScopedResource() }
}

@MainActor
@Observable
final class FileBrowser {
    private struct PaneBookmarks {
        let root: Data
        let folder: Data?
    }

    let documents: URL
    var panes: [URL]
    var roots: [URL]
    var active = 0
    var listing = [[BrowserItem](), [BrowserItem]()]
    var selections = [Set<URL>(), Set<URL>()]
    var shelf = [URL]() { didSet { releaseUnusedScopes() } }
    var recent = [URL]()
    var error: String?
    var busy = false
    @ObservationIgnored private var accessed = [URL: ScopedFolder]()
    @ObservationIgnored private var unavailableFolderBookmarks = [Data]()
    @ObservationIgnored private var unavailablePaneBookmarks = [Int: PaneBookmarks]()

    init() {
        let local = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0].standardizedFileURL
        documents = local
        panes = [local, local]
        roots = [local, local]
        try? FileManager.default.createDirectory(at: local, withIntermediateDirectories: true)
        restoreLocations()
        refresh()
    }

    func refresh() {
        for pane in panes.indices {
            do {
                let contents = try readDirectory(panes[pane], coordinated: roots[pane] != documents)
                listing[pane] = contents.map { url in
                    let info = try? url.resourceValues(forKeys: [.isDirectoryKey, .fileSizeKey])
                    return BrowserItem(url: url, isDirectory: info?.isDirectory == true, size: info?.fileSize)
                }.sorted { a, b in
                    if a.isDirectory != b.isDirectory { return a.isDirectory }
                    return a.name.localizedStandardCompare(b.name) == .orderedAscending
                }
                selections[pane].formIntersection(Set(listing[pane].map(\.url)))
            } catch {
                listing[pane] = []
                self.error = error.localizedDescription
            }
        }
    }

    func visit(_ directory: URL, in pane: Int) {
        guard isInside(directory, root: roots[pane]) else {
            error = FileBrowserError.outsideFolder.localizedDescription
            return
        }
        let folder: URL
        do {
            folder = try accessibleFolder(directory)
        } catch {
            self.error = error.localizedDescription
            return
        }
        showFolder(folder, in: pane)
    }

    func useFolder(_ directory: URL, in pane: Int) {
        guard !busy else { return }
        let folder: URL
        do {
            folder = try accessibleFolder(directory)
        } catch {
            self.error = error.localizedDescription
            return
        }
        roots[pane] = folder
        recent.removeAll { $0 == folder }
        recent.insert(folder, at: 0)
        if recent.count > 12 { recent.removeLast(recent.count - 12) }
        showFolder(folder, in: pane)
    }

    func useDocuments(in pane: Int) {
        guard !busy else { return }
        do {
            let folder = try accessibleFolder(documents)
            roots[pane] = folder
            showFolder(folder, in: pane)
        } catch {
            self.error = error.localizedDescription
        }
    }

    private func showFolder(_ folder: URL, in pane: Int) {
        active = pane
        unavailablePaneBookmarks.removeValue(forKey: pane)
        panes[pane] = folder
        selections[pane].removeAll()
        persistLocations()
        releaseUnusedScopes()
        refresh()
    }

    func mark(_ item: BrowserItem, pane: Int) {
        active = pane
        if !selections[pane].insert(item.url).inserted {
            selections[pane].remove(item.url)
        }
    }

    func collect(_ paths: [URL]) {
        for path in paths where !shelf.contains(path) {
            shelf.append(path)
        }
    }

    func mkdir(_ name: String, pane: Int) {
        let directory = panes[pane]
        perform {
            let target = try child(name, in: directory)
            try coordinateWrite(directory, options: .forMerging) { folder in
                try FileManager.default.createDirectory(at: folder.appendingPathComponent(target.lastPathComponent),
                                                        withIntermediateDirectories: false)
            }
        }
    }

    func rename(_ item: URL, to name: String) {
        perform {
            let target = try child(name, in: item.deletingLastPathComponent())
            if item != target {
                try coordinateWrite(item, options: .forMoving) { source in
                    try exclusiveRename(source, source.deletingLastPathComponent().appendingPathComponent(target.lastPathComponent))
                }
            }
        }
    }

    func transfer(_ paths: [URL], to pane: Int, move: Bool) {
        guard !paths.isEmpty else { return }
        let directory = panes[pane]
        perform {
            for input in paths {
                if Task.isCancelled { throw CancellationError() }
                if move {
                    try moveItem(input, to: directory)
                } else {
                    try copyCoordinatedItem(input, to: directory)
                }
            }
        }
    }

    func recoverableRemove(_ paths: [URL]) {
        guard !paths.isEmpty else { return }
        perform {
            for input in paths {
                if Task.isCancelled { throw CancellationError() }
                try coordinateWrite(input, options: .forMoving, retain)
            }
        }
    }

    private func perform(_ action: @escaping @Sendable () throws -> Void) {
        guard !busy else { return }
        busy = true
        Task {
            defer { busy = false; releaseUnusedScopes(); refresh() }
            do {
                try await Task.detached(priority: .userInitiated, operation: action).value
            } catch {
                self.error = error.localizedDescription
            }
        }
    }

    private func persistLocations() {
        let defaults = UserDefaults.standard
        func bookmark(_ folder: URL) -> Data? {
            try? (accessed[folder]?.url ?? folder).bookmarkData(options: .minimalBookmark)
        }
        let availableBookmarks = recent.compactMap(bookmark)
        let waitingBookmarks = unavailableFolderBookmarks.filter { !availableBookmarks.contains($0) }
        defaults.set(Array((availableBookmarks + waitingBookmarks).prefix(12)), forKey: "directoryBookmarks")
        for pane in panes.indices {
            if let unavailable = unavailablePaneBookmarks[pane] {
                defaults.set(unavailable.root, forKey: "paneRoot\(pane)")
                defaults.set(unavailable.folder, forKey: "paneFolder\(pane)")
            } else {
                defaults.set(bookmark(roots[pane]), forKey: "paneRoot\(pane)")
                defaults.set(bookmark(panes[pane]), forKey: "paneFolder\(pane)")
            }
        }
        defaults.set(active, forKey: "activePane")
    }

    private func restoreLocations() {
        let defaults = UserDefaults.standard
        func resolve(_ data: Data?) -> URL? {
            guard let data else { return nil }
            var stale = false
            return try? URL(resolvingBookmarkData: data, options: [.withoutUI, .withoutImplicitStartAccessing],
                            bookmarkDataIsStale: &stale)
        }
        let bookmarks = defaults.array(forKey: "directoryBookmarks") as? [Data] ?? []
        for data in bookmarks.prefix(12) {
            guard let url = resolve(data), let folder = try? accessibleFolder(url) else {
                if !unavailableFolderBookmarks.contains(data) { unavailableFolderBookmarks.append(data) }
                continue
            }
            if !recent.contains(folder) {
                recent.append(folder)
            }
        }
        for pane in panes.indices {
            guard let savedRoot = defaults.data(forKey: "paneRoot\(pane)") else { continue }
            let savedFolder = defaults.data(forKey: "paneFolder\(pane)")
            let rootURL = resolve(savedRoot)
            guard let rootURL, let root = try? accessibleFolder(rootURL) else {
                if rootURL.map({ isInside($0, root: documents) }) != true {
                    unavailablePaneBookmarks[pane] = PaneBookmarks(root: savedRoot, folder: savedFolder)
                }
                continue
            }
            roots[pane] = root
            panes[pane] = root
            guard let savedFolder else { continue }
            let folderURL = resolve(savedFolder)
            if let folderURL, !isInside(folderURL, root: root) { continue }
            if let folderURL, let folder = try? accessibleFolder(folderURL) {
                panes[pane] = folder
            } else if !isInside(root, root: documents) {
                unavailablePaneBookmarks[pane] = PaneBookmarks(root: savedRoot, folder: savedFolder)
            }
        }
        active = min(max(0, defaults.integer(forKey: "activePane")), 1)
        persistLocations()
        releaseUnusedScopes()
    }

    private func accessibleFolder(_ url: URL) throws -> URL {
        let folder = url.standardizedFileURL
        let scope = accessed[folder] ?? ScopedFolder(url)
        _ = try readDirectory(scope?.url ?? folder, coordinated: !isInside(folder, root: documents))
        accessed[folder] = scope
        return folder
    }

    private func releaseUnusedScopes() {
        guard !busy else { return }
        var inUse = Set(roots + panes + recent)
        for item in shelf {
            if let root = accessed.keys.filter({ containsPath(item.path, root: $0.path) })
                .max(by: { $0.path.count < $1.path.count }) {
                inUse.insert(root)
            }
        }
        accessed = accessed.filter { inUse.contains($0.key) }
    }
}

private func readDirectory(_ folder: URL, coordinated: Bool) throws -> [URL] {
    func contents(of url: URL) throws -> [URL] {
        try FileManager.default.contentsOfDirectory(at: url, includingPropertiesForKeys: [.isDirectoryKey, .fileSizeKey],
                                                    options: [.skipsHiddenFiles])
    }
    if !coordinated { return try contents(of: folder) }
    var coordination: NSError?
    var result: Result<[URL], Error>?
    NSFileCoordinator().coordinate(readingItemAt: folder, options: .withoutChanges, error: &coordination) { url in
        result = Result { try contents(of: url) }
    }
    if let coordination { throw coordination }
    guard let result else { throw CocoaError(.fileReadUnknown) }
    return try result.get()
}

private func isInside(_ folder: URL, root: URL) -> Bool {
    let path = folder.resolvingSymlinksInPath().standardizedFileURL.path
    let base = root.resolvingSymlinksInPath().standardizedFileURL.path
    return containsPath(path, root: base)
}

private func containsPath(_ path: String, root: String) -> Bool {
    path == root || path.hasPrefix(root.hasSuffix("/") ? root : root + "/")
}

private func child(_ name: String, in directory: URL) throws -> URL {
    let value = name.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !value.isEmpty, value != ".", value != "..", !value.contains("/"), !value.contains("\0") else {
        throw FileBrowserError.invalidName
    }
    return directory.appendingPathComponent(value)
}

private func exclusiveRename(_ source: URL, _ target: URL) throws {
    let result = source.withUnsafeFileSystemRepresentation { from in
        target.withUnsafeFileSystemRepresentation { to in
            renamex_np(from, to, UInt32(RENAME_EXCL))
        }
    }
    guard result == 0 else {
        if errno == EEXIST { throw FileBrowserError.duplicate(target) }
        throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
    }
}

private func copyItem(_ source: URL, to directory: URL, verify: Bool = false) throws {
    let realSource = source.resolvingSymlinksInPath().standardizedFileURL.path
    let realDirectory = directory.resolvingSymlinksInPath().standardizedFileURL.path
    guard realDirectory != realSource, !realDirectory.hasPrefix(realSource + "/") else {
        throw FileBrowserError.outsideFolder
    }
    let target = directory.appendingPathComponent(source.lastPathComponent)
    let temporary = directory.appendingPathComponent(".xfolder-copy-" + UUID().uuidString)
    try FileManager.default.createDirectory(at: temporary, withIntermediateDirectories: false)
    defer { try? FileManager.default.removeItem(at: temporary) }
    let staged = temporary.appendingPathComponent("item")
    try FileManager.default.copyItem(at: source, to: staged)
    if verify && !FileManager.default.contentsEqual(atPath: source.path, andPath: staged.path) {
        throw FileBrowserError.changedFile
    }
    try exclusiveRename(staged, target)
}

private func copyCoordinatedItem(_ source: URL, to directory: URL) throws {
    var coordination: NSError?
    var failure: Error?
    NSFileCoordinator().coordinate(readingItemAt: source, options: [],
                                   writingItemAt: directory, options: .forMerging, error: &coordination) { input, output in
        do { try copyItem(input, to: output) }
        catch { failure = error }
    }
    if let coordination { throw coordination }
    if let failure { throw failure }
}

private func coordinateWrite(_ url: URL, options: NSFileCoordinator.WritingOptions,
                             _ action: (URL) throws -> Void) throws {
    var coordination: NSError?
    var failure: Error?
    NSFileCoordinator().coordinate(writingItemAt: url, options: options, error: &coordination) { resolved in
        do { try action(resolved) }
        catch { failure = error }
    }
    if let coordination { throw coordination }
    if let failure { throw failure }
}

private func moveItem(_ source: URL, to directory: URL) throws {
    var coordination: NSError?
    var failure: Error?
    NSFileCoordinator().coordinate(writingItemAt: source, options: .forMoving,
                                   writingItemAt: directory, options: .forMerging, error: &coordination) { input, output in
        do { try moveCoordinatedItem(input, to: output) }
        catch { failure = error }
    }
    if let coordination { throw coordination }
    if let failure { throw failure }
}

private func moveCoordinatedItem(_ source: URL, to directory: URL) throws {
    guard !isInside(directory, root: source) else { throw FileBrowserError.outsideFolder }
    do {
        try exclusiveRename(source, directory.appendingPathComponent(source.lastPathComponent))
    } catch let error as POSIXError where error.code == .EXDEV {
        try copyItem(source, to: directory, verify: true)
        try retain(source)
    }
}

private func retain(_ item: URL) throws {
    let parked = item.deletingLastPathComponent().appendingPathComponent(".xfolder-recovery-" + UUID().uuidString)
    try FileManager.default.createDirectory(at: parked, withIntermediateDirectories: false)
    do {
        try exclusiveRename(item, parked.appendingPathComponent(item.lastPathComponent))
    } catch {
        try? FileManager.default.removeItem(at: parked)
        throw error
    }
}
