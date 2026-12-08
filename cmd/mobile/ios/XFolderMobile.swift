import SwiftUI
import UniformTypeIdentifiers

@main
struct XFolderMobile: App {
    var body: some Scene {
        WindowGroup { MobileBrowserView() }
    }
}

private struct MobileBrowserView: View {
    private static let dragType = "dev.xfolder.mobile.pane-selection"
    private struct DragSelection {
        let id = UUID()
        let pane: Int
        let folder: URL
        let paths: [URL]
    }

    @State private var browser = FileBrowser()
    @State private var drag: DragSelection?
    @State private var importing = false
    @State private var showLocations = false
    @State private var openImporterAfterSheet = false
    @State private var showShelf = false
    @State private var showActions = false
    @State private var editing: URL?
    @State private var showName = false
    @State private var name = ""
    @Environment(\.horizontalSizeClass) private var width
    @Environment(\.colorScheme) private var theme

    private var fileSurface: Color {
        theme == .dark ? Color(red: 20 / 255.0, green: 23 / 255.0, blue: 28 / 255.0) : .white
    }

    private var markedSurface: Color {
        theme == .dark
            ? Color(red: 27 / 255.0, green: 41 / 255.0, blue: 66 / 255.0)
            : Color(red: 235 / 255.0, green: 242 / 255.0, blue: 1)
    }

    var body: some View {
        @Bindable var model = browser
        NavigationStack {
            HStack(spacing: 1) {
                if width == .regular {
                    pane(0)
                    pane(1)
                } else {
                    pane(browser.active)
                }
            }
            .background(theme == .dark ? Color(red: 0.055, green: 0.063, blue: 0.078) : Color(red: 0.953, green: 0.957, blue: 0.965))
            .navigationTitle(width == .regular ? "XFolder" : browser.panes[browser.active].lastPathComponent)
            .navigationBarTitleDisplayMode(.large)
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button("位置", systemImage: "sidebar.left") { showLocations = true }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    Button("操作", systemImage: "ellipsis.circle") { showActions = true }
                        .disabled(browser.busy)
                }
            }
            .safeAreaInset(edge: .bottom, alignment: .trailing) {
                Button {
                    showShelf = true
                } label: {
                    Label(browser.shelf.isEmpty ? "暂存架" : "暂存架 \(browser.shelf.count)", systemImage: "tray")
                        .font(.subheadline.weight(.semibold)).padding(.horizontal, 14).padding(.vertical, 9)
                        .background(.regularMaterial, in: Capsule())
                }
                .onDrop(of: [Self.dragType], isTargeted: nil) { acceptDrop($0, in: nil) }
                .padding(.trailing, 16).padding(.bottom, 8)
            }
        }
        .tint(theme == .dark ? Color(red: 0.298, green: 0.553, blue: 1) : Color(red: 0.145, green: 0.388, blue: 0.922))
        .fileImporter(isPresented: $importing, allowedContentTypes: [.folder]) { result in
            switch result {
            case .success(let folder): browser.useFolder(folder, in: browser.active)
            case .failure(let error): browser.error = error.localizedDescription
            }
        }
         .sheet(isPresented: $showLocations, onDismiss: {
            if openImporterAfterSheet {
                openImporterAfterSheet = false
                importing = true
            }
        }) { locations }
        .sheet(isPresented: $showShelf) { shelf }
        .confirmationDialog("文件操作", isPresented: $showActions, titleVisibility: .visible) { actions }
        .alert(editing == nil ? "新建文件夹" : "重命名", isPresented: $showName) {
            TextField("名称", text: $name)
            Button("取消", role: .cancel) { }
            Button("确认") {
                if let editing { browser.rename(editing, to: name) } else { browser.mkdir(name, pane: browser.active) }
            }
        }
        .alert("操作结果", isPresented: Binding(get: { model.error != nil }, set: { if !$0 { model.error = nil } })) {
            Button("关闭", role: .cancel) { model.error = nil }
        } message: { Text(model.error ?? "") }
    }

    private func pane(_ index: Int) -> some View {
        VStack(spacing: 0) {
            HStack {
                Button("上一级", systemImage: "chevron.up") {
                    browser.visit(browser.panes[index].deletingLastPathComponent(), in: index)
                }
                .labelStyle(.iconOnly)
                .disabled(browser.panes[index] == browser.roots[index])
                Text(browser.panes[index].lastPathComponent).font(.subheadline.weight(.semibold)).lineLimit(1)
                Spacer()
                Text("\(browser.listing[index].count) 项").font(.caption).foregroundStyle(.secondary)
                if browser.active == index && browser.busy { ProgressView().controlSize(.small) }
                if width == .compact {
                    Button("切换窗格", systemImage: "square.split.2x1") { browser.active = 1 - index }.labelStyle(.iconOnly)
                }
            }
            .padding(.horizontal, 14).padding(.vertical, 9)
            .background(browser.active == index ? Color.accentColor.opacity(0.09) : .clear)
            GeometryReader { geometry in
                ScrollView {
                    LazyVStack(spacing: 0) {
                        ForEach(browser.listing[index]) { item in
                            fileRow(item, pane: index)
                            Divider().padding(.leading, 38)
                        }
                    }
                    .frame(maxWidth: .infinity, minHeight: geometry.size.height, alignment: .top)
                    .contentShape(Rectangle())
                    .onDrop(of: [Self.dragType], isTargeted: nil) { acceptDrop($0, in: index) }
                }
                .refreshable { browser.refresh() }
                .overlay {
                    if browser.listing[index].isEmpty {
                        ContentUnavailableView("空文件夹", systemImage: "folder")
                            .allowsHitTesting(false)
                    }
                }
            }
        }
        .background(theme == .dark ? Color(red: 0.035, green: 0.039, blue: 0.051) : .white)
        .onDrop(of: [Self.dragType], isTargeted: nil) { acceptDrop($0, in: index) }
    }

    private func fileRow(_ item: BrowserItem, pane index: Int) -> some View {
        let selected = browser.selections[index].contains(item.url)
        return HStack {
            Button {
                browser.active = index
                if !browser.selections[index].isEmpty || !item.isDirectory {
                    browser.mark(item, pane: index)
                } else {
                    browser.visit(item.url, in: index)
                }
            } label: {
                HStack {
                    Image(systemName: item.isDirectory ? "folder" : "doc")
                        .foregroundStyle(item.isDirectory ? Color.accentColor : Color.secondary)
                    Text(item.name).lineLimit(1).foregroundStyle(.primary)
                    Spacer()
                    if selected {
                        Image(systemName: "checkmark.circle.fill").foregroundStyle(.tint)
                    } else if item.isDirectory {
                        Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary)
                    } else if let size = item.size {
                        Text(ByteCountFormatter.string(fromByteCount: Int64(size), countStyle: .file))
                            .font(.caption).foregroundStyle(.secondary)
                    }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .onLongPressGesture { browser.mark(item, pane: index) }
            .accessibilityAddTraits(selected ? .isSelected : [])
            .contextMenu {
                if item.isDirectory {
                    Button("打开") { browser.visit(item.url, in: index) }
                } else {
                    ShareLink("分享", item: item.url)
                }
                Button("加入暂存架") { browser.collect([item.url]) }
                Button("重命名") { startName(item.url, in: index) }
            }
            Image(systemName: "line.3.horizontal")
                .font(.caption)
                .foregroundStyle(.secondary)
                .frame(width: 32, height: 32)
                .contentShape(Rectangle())
                .accessibilityLabel("拖移 \(item.name)")
                .onDrag { startDrag(item, in: index) }
        }
        .padding(.horizontal, 16)
        .frame(minHeight: 44)
        .background(selected ? markedSurface : fileSurface)
    }

    private func startDrag(_ item: BrowserItem, in pane: Int) -> NSItemProvider {
        let provider = NSItemProvider()
        guard !browser.busy else { return provider }
        let paths = browser.selections[pane].contains(item.url)
            ? browser.listing[pane].map(\.url).filter { browser.selections[pane].contains($0) }
            : [item.url]
        let selection = DragSelection(pane: pane, folder: browser.panes[pane], paths: paths)
        let token = Data(selection.id.uuidString.utf8)
        drag = selection
        provider.registerDataRepresentation(forTypeIdentifier: Self.dragType, visibility: .ownProcess) { complete in
            complete(token, nil)
            return nil
        }
        return provider
    }

    private func acceptDrop(_ providers: [NSItemProvider], in destination: Int?) -> Bool {
        guard let drag, destination != drag.pane, !browser.busy,
            let provider = providers.first(where: { $0.hasItemConformingToTypeIdentifier(Self.dragType) })
        else { return false }
        let target = destination.map { browser.panes[$0] }
        _ = provider.loadDataRepresentation(forTypeIdentifier: Self.dragType) { token, _ in
            Task { @MainActor in
                guard token == Data(drag.id.uuidString.utf8), self.drag?.id == drag.id,
                    browser.panes[drag.pane] == drag.folder, !browser.busy,
                    Set(drag.paths).isSubset(of: Set(browser.listing[drag.pane].map(\.url)))
                else { return }
                self.drag = nil
                if let destination {
                    guard browser.panes[destination] == target else { return }
                    browser.transfer(drag.paths, to: destination, move: false)
                } else {
                    browser.collect(drag.paths)
                }
            }
        }
        return true
    }

    private var selected: [URL] {
        browser.listing[browser.active].map(\.url).filter { browser.selections[browser.active].contains($0) }
    }

    @ViewBuilder private var actions: some View {
        Button("新建文件夹") { startName(nil, in: browser.active) }
        if !selected.isEmpty {
            if let only = selected.first, selected.count == 1 {
                Button("重命名") { startName(only, in: browser.active) }
            }
            Button("加入暂存架") { browser.collect(selected) }
            Button("复制到另一窗格") { browser.transfer(selected, to: 1 - browser.active, move: false) }
            Button("移动到另一窗格") { browser.transfer(selected, to: 1 - browser.active, move: true) }
            Button("移至恢复区", role: .destructive) { browser.recoverableRemove(selected) }
            Button("清除选择") { browser.selections[browser.active].removeAll() }
        }
    }

    private var locations: some View {
        NavigationStack {
            List {
                Section("本地存储") {
                    Button("XFolder 文稿", systemImage: "internaldrive") {
                        browser.useDocuments(in: browser.active); showLocations = false
                    }
                    Button("授权文件夹", systemImage: "folder.badge.plus") {
                        openImporterAfterSheet = true
                        showLocations = false
                    }
                }
                if !browser.recent.isEmpty {
                    Section("已授权位置") {
                        ForEach(browser.recent, id: \.self) { folder in
                            Button(folder.lastPathComponent) {
                                browser.useFolder(folder, in: browser.active); showLocations = false
                            }
                        }
                    }
                }
            }
            .navigationTitle("位置")
            .toolbar { Button("完成") { showLocations = false } }
        }
    }

    private var shelf: some View {
        NavigationStack {
            List {
                ForEach(browser.shelf, id: \.self) { item in
                    Text(item.lastPathComponent)
                }.onDelete { browser.shelf.remove(atOffsets: $0) }
            }
            .overlay {
                if browser.shelf.isEmpty {
                    ContentUnavailableView("暂存架为空", systemImage: "tray")
                }
            }
            .navigationTitle("暂存架")
            .toolbar {
                ToolbarItem(placement: .topBarLeading) { Button("关闭") { showShelf = false } }
                ToolbarItem(placement: .topBarTrailing) {
                    Button("复制到当前窗格") {
                        browser.transfer(browser.shelf, to: browser.active, move: false)
                        showShelf = false
                    }.disabled(browser.shelf.isEmpty || browser.busy)
                }
            }
        }
    }

    private func startName(_ item: URL?, in pane: Int) {
        browser.active = pane
        editing = item
        name = item?.lastPathComponent ?? ""
        showName = true
    }
}
