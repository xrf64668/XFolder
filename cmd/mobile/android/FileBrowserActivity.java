package dev.xfolder.mobile;

import android.app.Activity;
import android.app.AlertDialog;
import android.app.Dialog;
import android.content.ClipData;
import android.content.Intent;
import android.content.res.Configuration;
import android.database.Cursor;
import android.graphics.Color;
import android.graphics.Typeface;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.DocumentsContract;
import android.text.InputType;
import android.view.Gravity;
import android.view.DragEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.widget.Button;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import android.webkit.MimeTypeMap;

import java.io.File;
import java.io.InputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.Locale;
import java.util.stream.Stream;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Comparator;
import java.util.HashSet;
import java.util.List;
import java.util.Set;
import java.util.UUID;
import java.util.concurrent.Executors;
import java.util.concurrent.ExecutorService;

public final class FileBrowserActivity extends Activity {
    private static final int OPEN_FOLDER = 24;
    private static final int SHEET_CONTENT = View.generateViewId();
    private static final int MATCH = ViewGroup.LayoutParams.MATCH_PARENT;
    private static final int WRAP = ViewGroup.LayoutParams.WRAP_CONTENT;
    private static final String FOLDER = DocumentsContract.Document.MIME_TYPE_DIR;
    private static final String OCTET_STREAM = "application/octet-stream";

    private static final class Item {
        final String name;
        final File file;
        final Uri tree;
        final Uri document;
        final String mime;

        Item(File file) {
            this.name = file.getName();
            this.file = file;
            this.tree = null;
            this.document = null;
            int dot = name.lastIndexOf('.');
            String inferred = dot < 0 ? null : MimeTypeMap.getSingleton()
                    .getMimeTypeFromExtension(name.substring(dot + 1).toLowerCase(Locale.ROOT));
            this.mime = file.isDirectory() ? FOLDER : inferred == null ? OCTET_STREAM : inferred;
        }

        Item(String name, Uri tree, Uri document, String mime) {
            this.name = name;
            this.file = null;
            this.tree = tree;
            this.document = document;
            this.mime = mime;
        }

        boolean folder() { return FOLDER.equals(mime); }
        String key() { return file != null ? file.getPath() : document.toString(); }
    }

    private static final class Pane {
        final List<Item> history = new ArrayList<>();
        final Set<String> marked = new HashSet<>();

        Pane(Item root) { history.add(root); }
        Item current() { return history.get(history.size() - 1); }
        void open(Item item) { history.add(item); marked.clear(); }
        void root(Item item) { history.clear(); open(item); }
    }

    private static final class DragSelection {
        final int pane;
        final Item folder;
        final List<Item> items;

        DragSelection(int pane, Item folder, List<Item> items) {
            this.pane = pane;
            this.folder = folder;
            this.items = items;
        }
    }

    private final List<Item> shelf = new ArrayList<>();
    private final ExecutorService files = Executors.newSingleThreadExecutor();
    private final Pane[] panes = new Pane[2];
    private Item localRoot;
    private int active;
    private int foreground, muted, base, surface, accent, selected;
    private boolean busy;

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        boolean dark = (getResources().getConfiguration().uiMode & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES;
        foreground = Color.parseColor(dark ? "#F1F3F7" : "#111318");
        muted = Color.parseColor(dark ? "#9CA3B2" : "#525866");
        base = Color.parseColor(dark ? "#090A0D" : "#F3F4F6");
        surface = Color.parseColor(dark ? "#14171C" : "#FFFFFF");
        accent = Color.parseColor(dark ? "#4C8DFF" : "#2563EB");
        selected = Color.parseColor(dark ? "#1B2942" : "#EBF2FF");
        getWindow().setStatusBarColor(base);
        getWindow().setNavigationBarColor(base);
        File documents = new File(getFilesDir(), "Documents");
        documents.mkdirs();
        localRoot = new Item(documents);
        boolean lostPermission = false;
        for (int index = 0; index < panes.length; index++) {
            panes[index] = new Pane(localRoot);
            String savedTree = getPreferences(MODE_PRIVATE).getString("pane" + index, null);
            if (savedTree != null) {
                Uri tree = Uri.parse(savedTree);
                boolean readable = getContentResolver().getPersistedUriPermissions().stream()
                        .anyMatch(grant -> grant.isReadPermission() && grant.getUri().equals(tree));
                if (readable) {
                    try { panes[index].root(fromTree(tree)); }
                    catch (RuntimeException unavailable) { lostPermission = true; }
                } else {
                    getPreferences(MODE_PRIVATE).edit().remove("pane" + index).apply();
                    lostPermission = true;
                }
            }
        }
        render();
        if (lostPermission) alert("保存的位置暂时无法读取，已打开 XFolder 本地存储。");
    }

    private Item fromTree(Uri tree) {
        String id = DocumentsContract.getTreeDocumentId(tree);
        Uri document = DocumentsContract.buildDocumentUriUsingTree(tree, id);
        try (Cursor cursor = getContentResolver().query(document,
                new String[]{DocumentsContract.Document.COLUMN_DISPLAY_NAME}, null, null, null)) {
            if (cursor == null || !cursor.moveToFirst()) throw new IllegalStateException("已授权位置无法读取");
            return new Item(cursor.getString(0), tree, document, FOLDER);
        }
    }

    private List<Item> entries(Item directory) {
        return entries(directory, false);
    }

    private List<Item> entries(Item directory, boolean includeHidden) {
        List<Item> children = new ArrayList<>();
        if (directory.file != null) {
            File[] found = directory.file.listFiles();
            if (found == null) throw new IllegalStateException("无法读取本地目录");
            for (File file : found) if (includeHidden || !file.getName().startsWith(".")) children.add(new Item(file));
        } else {
            String id = DocumentsContract.getDocumentId(directory.document);
            Uri query = DocumentsContract.buildChildDocumentsUriUsingTree(directory.tree, id);
            try (Cursor cursor = getContentResolver().query(query, new String[]{
                DocumentsContract.Document.COLUMN_DOCUMENT_ID,
                DocumentsContract.Document.COLUMN_DISPLAY_NAME,
                DocumentsContract.Document.COLUMN_MIME_TYPE
            }, null, null, null)) {
                if (cursor == null) throw new IllegalStateException("无法读取文件提供方目录");
                if (cursor.getExtras().getBoolean(DocumentsContract.EXTRA_LOADING)) {
                    throw new IllegalStateException("文件提供方仍在加载目录");
                }
                while (cursor.moveToNext()) {
                    Uri link = DocumentsContract.buildDocumentUriUsingTree(directory.tree, cursor.getString(0));
                    children.add(new Item(cursor.getString(1), directory.tree, link, cursor.getString(2)));
                }
            }
        }
        children.sort(Comparator.comparing((Item item) -> !item.folder()).thenComparing(item -> item.name, String.CASE_INSENSITIVE_ORDER));
        return children;
    }

    private void render() {
        LinearLayout content = vertical();
        content.setBackgroundColor(base);
        content.setPadding(dp(12), dp(8), dp(12), dp(8));
        TextView heading = label("XFolder", 29, foreground);
        heading.setTypeface(null, Typeface.BOLD);
        content.addView(heading);

        LinearLayout tools = new LinearLayout(this);
        tools.addView(button("位置", this::locations));
        tools.addView(button("切换窗格", () -> { active = 1 - active; render(); }));
        tools.addView(button(busy ? "处理中" : "操作", () -> { if (!busy) actions(); }));
        content.addView(tools);

        LinearLayout body = new LinearLayout(this);
        boolean tablet = getResources().getConfiguration().screenWidthDp >= 600;
        if (tablet) {
            body.addView(pane(0), new LinearLayout.LayoutParams(0, MATCH, 1));
            body.addView(pane(1), new LinearLayout.LayoutParams(0, MATCH, 1));
        } else {
            body.addView(pane(active), new LinearLayout.LayoutParams(MATCH, MATCH));
        }
        content.addView(body, new LinearLayout.LayoutParams(MATCH, 0, 1));

        Button tray = button(shelf.isEmpty() ? "暂存架" : "暂存架 · " + shelf.size(), this::showShelf);
        attachDropTarget(tray, -1);
        LinearLayout.LayoutParams shelfLayout = new LinearLayout.LayoutParams(WRAP, WRAP);
        shelfLayout.gravity = Gravity.END;
        content.addView(tray, shelfLayout);
        setContentView(content);
    }

    private View pane(int index) {
        Pane pane = panes[index];
        LinearLayout panel = vertical();
        attachDropTarget(panel, index);
        panel.setBackgroundColor(surface);
        panel.setPadding(dp(6), dp(6), dp(6), dp(6));
        Button title = button(pane.history.size() > 1 ? "‹  " + pane.current().name : pane.current().name, () -> {
            if (pane.history.size() > 1) pane.history.remove(pane.history.size() - 1);
            pane.marked.clear();
            active = index;
            render();
        });
        title.setTextColor(index == active ? accent : muted);
        panel.addView(title);
        ScrollView scroll = new ScrollView(this);
        LinearLayout rows = vertical();
        scroll.addView(rows);
        panel.addView(scroll, new LinearLayout.LayoutParams(MATCH, 0, 1));
        List<Item> children;
        try { children = entries(pane.current()); }
        catch (RuntimeException error) {
            rows.addView(label("无法读取该位置", 15, muted));
            return panel;
        }
        if (children.isEmpty()) rows.addView(label("文件夹为空", 14, muted));
        for (Item item : children) {
            boolean marked = pane.marked.contains(item.key());
            TextView row = label((marked ? "✓  " : item.folder() ? "▸  " : "     ") + item.name, 15, foreground);
            row.setPadding(dp(12), dp(12), dp(8), dp(12));
            row.setBackgroundColor(marked ? selected : surface);
            row.setOnClickListener(view -> {
                active = index;
                if (item.folder() && pane.marked.isEmpty()) pane.open(item);
                else mark(pane, item);
                render();
            });
            row.setOnLongClickListener(view -> {
                active = index;
                mark(pane, item);
                render();
                return true;
            });
            LinearLayout line = new LinearLayout(this);
            line.setGravity(Gravity.CENTER_VERTICAL);
            line.addView(row, new LinearLayout.LayoutParams(0, WRAP, 1));
            TextView handle = label("☰", 14, muted);
            handle.setGravity(Gravity.CENTER);
            handle.setContentDescription("拖移 " + item.name);
            handle.setOnLongClickListener(view -> {
                if (busy) return false;
                List<Item> picked = new ArrayList<>();
                if (pane.marked.contains(item.key())) {
                    for (Item entry : children) if (pane.marked.contains(entry.key())) picked.add(entry);
                } else {
                    picked.add(item);
                }
                DragSelection drag = new DragSelection(index, pane.current(), picked);
                return row.startDragAndDrop(ClipData.newPlainText("XFolder", ""), new View.DragShadowBuilder(row), drag, 0);
            });
            line.addView(handle, new LinearLayout.LayoutParams(dp(44), dp(44)));
            rows.addView(line);
        }
        return panel;
    }

    private void mark(Pane pane, Item item) {
        if (!pane.marked.add(item.key())) pane.marked.remove(item.key());
    }

    private void attachDropTarget(View target, int pane) {
        target.setOnDragListener((view, event) -> {
            if (!(event.getLocalState() instanceof DragSelection)) return false;
            DragSelection drag = (DragSelection) event.getLocalState();
            if (drag.pane == pane) return false;
            switch (event.getAction()) {
                case DragEvent.ACTION_DRAG_STARTED:
                    return !busy;
                case DragEvent.ACTION_DRAG_ENTERED:
                    view.setAlpha(0.78f);
                    return true;
                case DragEvent.ACTION_DRAG_EXITED:
                case DragEvent.ACTION_DRAG_ENDED:
                    view.setAlpha(1f);
                    return true;
                case DragEvent.ACTION_DROP:
                    if (busy || !panes[drag.pane].current().key().equals(drag.folder.key())) return false;
                    if (pane < 0) {
                        view.post(() -> {
                            collect(drag.items);
                            render();
                        });
                    } else {
                        Item folder = panes[pane].current();
                        view.post(() -> runFile(() -> copyFiles(drag.items, folder)));
                    }
                    return true;
                default:
                    return true;
            }
        });
    }

    private void collect(List<Item> items) {
        for (Item item : items) {
            if (shelf.stream().noneMatch(saved -> saved.key().equals(item.key()))) shelf.add(item);
        }
    }

    private void locations() {
        Dialog sheet = sheet("位置");
        LinearLayout body = sheet.findViewById(SHEET_CONTENT);
        body.addView(button("XFolder 本地存储", () -> {
            panes[active].root(localRoot);
            getPreferences(MODE_PRIVATE).edit().remove("pane" + active).apply();
            sheet.dismiss();
            render();
        }));
        body.addView(button("授权文件夹", () -> {
            sheet.dismiss();
            Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT_TREE);
            intent.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION |
                    Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION | Intent.FLAG_GRANT_PREFIX_URI_PERMISSION);
            startActivityForResult(intent, OPEN_FOLDER);
        }));
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request != OPEN_FOLDER || result != RESULT_OK || data == null || data.getData() == null) return;
        Uri tree = data.getData();
        try {
            int flags = data.getFlags() & (Intent.FLAG_GRANT_READ_URI_PERMISSION | Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            getContentResolver().takePersistableUriPermission(tree, flags);
            panes[active].root(fromTree(tree));
            getPreferences(MODE_PRIVATE).edit().putString("pane" + active, tree.toString()).apply();
            render();
        } catch (RuntimeException error) { alert(error.getMessage()); }
    }

    private void actions() {
        Dialog sheet = sheet("文件操作");
        LinearLayout body = sheet.findViewById(SHEET_CONTENT);
        Pane pane = panes[active];
        Item target = pane.current();
        List<Item> chosen = new ArrayList<>();
        try {
            for (Item file : entries(target)) if (pane.marked.contains(file.key())) chosen.add(file);
        } catch (RuntimeException error) { alert(error.getMessage()); return; }
        body.addView(button("新建文件夹", () -> {
            sheet.dismiss();
            askName("新建文件夹", "", name -> {
                if (target.file != null) Files.createDirectory(new File(target.file, name).toPath());
                else createProviderItem(target, FOLDER, name);
            });
        }));
        if (chosen.isEmpty()) return;
        body.addView(button("加入暂存架", () -> {
            collect(chosen);
            sheet.dismiss();
            render();
        }));
        Item other = panes[1 - active].current();
        if (canCopyTo(other)) {
            body.addView(button("复制到另一窗格", () -> {
                sheet.dismiss();
                runFile(() -> copyFiles(chosen, other));
            }));
        }
        if (target.file != null && other.file != null) {
            body.addView(button("移动到另一窗格", () -> {
                sheet.dismiss();
                runFile(() -> moveLocal(chosen, other.file));
            }));
        }
        if (target.document != null || other.document != null) {
            boolean nativeMove = sameProvider(target, other) && chosen.stream().allMatch(item ->
                    providerSupports(item, DocumentsContract.Document.FLAG_SUPPORTS_MOVE));
            boolean verifiedMove = canCopyTo(other) && chosen.stream().allMatch(item -> item.file != null ||
                    providerSupports(item, DocumentsContract.Document.FLAG_SUPPORTS_REMOVE)
                    || providerSupports(item, DocumentsContract.Document.FLAG_SUPPORTS_DELETE));
            if (nativeMove || verifiedMove) {
                body.addView(button("移动到另一窗格", () -> {
                    sheet.dismiss();
                    runFile(() -> {
                        if (nativeMove) moveProviderItems(chosen, target, other);
                        else moveAcrossProviders(chosen, target, other);
                    });
                }));
            }
        }
        if (chosen.size() == 1) {
            Item selectedItem = chosen.get(0);
            if (selectedItem.file != null || providerSupports(selectedItem,
                    DocumentsContract.Document.FLAG_SUPPORTS_RENAME)) body.addView(button("重命名", () -> {
                sheet.dismiss();
                askName("重命名", selectedItem.name, name -> {
                    if (name.equals(selectedItem.name)) return;
                    if (selectedItem.file != null) {
                        Files.move(selectedItem.file.toPath(), new File(target.file, name).toPath());
                    } else {
                        rejectProviderConflict(target, name, selectedItem.document);
                        Uri renamed = DocumentsContract.renameDocument(getContentResolver(), selectedItem.document, name);
                        if (renamed == null) throw new IOException("文件提供方拒绝重命名");
                        String actual = providerName(renamed);
                        if (!name.equals(actual)) throw new IOException("文件提供方将项目命名为：" + actual);
                    }
                });
            }));
        }
    }

    private void showShelf() {
        Dialog sheet = sheet("暂存架");
        LinearLayout body = sheet.findViewById(SHEET_CONTENT);
        Item target = panes[active].current();
        if (shelf.isEmpty()) body.addView(label("暂无暂存项目", 14, muted));
        for (Item entry : shelf) body.addView(label(entry.name, 15, foreground));
        if (!shelf.isEmpty()) {
            if (canCopyTo(target)) body.addView(button("复制到当前窗格", () -> {
                sheet.dismiss();
                List<Item> snapshot = new ArrayList<>(shelf);
                runFile(() -> copyFiles(snapshot, target));
            }));
            body.addView(button("清空暂存架", () -> {
                shelf.clear(); sheet.dismiss(); render();
            }));
        }
    }

    private boolean canCopyTo(Item target) {
        return target.file != null || providerSupports(target, DocumentsContract.Document.FLAG_DIR_SUPPORTS_CREATE);
    }

    private boolean providerSupports(Item item, int flag) {
        try (Cursor cursor = getContentResolver().query(item.document,
                new String[]{DocumentsContract.Document.COLUMN_FLAGS}, null, null, null)) {
            return cursor != null && cursor.moveToFirst() && (cursor.getInt(0) & flag) != 0;
        } catch (RuntimeException error) {
            return false;
        }
    }

    private String providerName(Uri document) throws IOException {
        try (Cursor cursor = getContentResolver().query(document,
                new String[]{DocumentsContract.Document.COLUMN_DISPLAY_NAME}, null, null, null)) {
            if (cursor == null || !cursor.moveToFirst()) throw new IOException("无法核实文件提供方的项目名称");
            return cursor.getString(0);
        }
    }

    private void rejectProviderConflict(Item parent, String name, Uri excluded) throws IOException {
        for (Item existing : entries(parent)) {
            if (!existing.document.equals(excluded) && existing.name.equalsIgnoreCase(name)) {
                throw new IOException("同名项目已存在：" + name);
            }
        }
    }

    private Uri createProviderItem(Item parent, String mime, String name) throws IOException {
        Set<String> before = new HashSet<>();
        for (Item existing : entries(parent)) {
            if (existing.name.equalsIgnoreCase(name)) throw new IOException("同名项目已存在：" + name);
            before.add(existing.key());
        }
        Uri created = DocumentsContract.createDocument(getContentResolver(), parent.document, mime, name);
        if (created == null) throw new IOException("文件提供方拒绝新建");
        if (before.contains(created.toString())) throw new IOException("文件提供方返回了一个已有项目");
        try {
            if (!name.equals(providerName(created))) throw new IOException("文件提供方无法使用该名称：" + name);
        } catch (IOException | RuntimeException error) {
            discardProviderCopy(created, error);
            throw error;
        }
        return created;
    }

    private void discardProviderCopy(Uri document, Exception failure) throws IOException {
        try {
            if (!DocumentsContract.deleteDocument(getContentResolver(), document)) throw new IOException();
        } catch (IOException | RuntimeException error) {
            throw new IOException("无法清理文件提供方中未完成的副本：" + document, failure);
        }
    }

    private Item copyToProvider(Item item, Item target, String name, int depth) throws IOException {
        if (depth > 128) throw new IOException("文件夹层级过深");
        rejectLocalLink(item);
        if (item.folder()) {
            List<Item> children = entries(item, true);
            Uri destination = createProviderItem(target, FOLDER, name);
            try {
                Item created = new Item(name, target.tree, destination, FOLDER);
                for (Item child : children) copyToProvider(child, created, checkedName(child.name), depth + 1);
                return created;
            } catch (IOException | RuntimeException error) {
                discardProviderCopy(destination, error);
                throw error;
            }
        }
        try (InputStream data = openItem(item)) {
            Uri destination = createProviderItem(target, item.mime, name);
            try (OutputStream output = getContentResolver().openOutputStream(destination, "w")) {
                if (output == null) throw new IOException("文件提供方拒绝写入新文件");
                byte[] buffer = new byte[64 * 1024];
                for (int count; (count = data.read(buffer)) != -1;) output.write(buffer, 0, count);
            } catch (IOException | RuntimeException error) {
                discardProviderCopy(destination, error);
                throw error;
            }
            return new Item(name, target.tree, destination, item.mime);
        }
    }

    private void copyFiles(List<Item> items, Item target) throws IOException {
        for (Item item : items) {
            copyToFolder(item, target);
        }
    }

    private Item copyToFolder(Item item, Item target) throws IOException {
        String name = checkedName(item.name);
        if (target.file == null) {
            rejectProviderDescendant(item, target);
            return copyToProvider(item, target, name, 0);
        }
        File destination = new File(target.file, name);
        if (destination.exists()) throw new IOException("同名项目已存在：" + item.name);
        if (item.file != null && item.folder() && target.file.getCanonicalFile().toPath().startsWith(item.file.getCanonicalFile().toPath())) {
            throw new IOException("无法复制到该目录的子目录");
        }
        Path stage = Files.createTempDirectory(target.file.toPath(), ".xfolder-copy-");
        try {
            Path staged = stage.resolve("item");
            copyItem(item, staged, 0);
            Files.move(staged, destination.toPath());
        } finally {
            try (Stream<Path> cleanup = Files.walk(stage)) {
                for (Path path : (Iterable<Path>)cleanup.sorted(Comparator.reverseOrder())::iterator) {
                    Files.deleteIfExists(path);
                }
            }
        }
        return new Item(destination);
    }

    private byte[] transferFingerprint(Item item, int depth) throws IOException {
        if (depth > 128) throw new IOException("文件夹层级过深");
        rejectLocalLink(item);
        MessageDigest hash;
        try { hash = MessageDigest.getInstance("SHA-256"); }
        catch (NoSuchAlgorithmException error) { throw new IOException(error); }
        hash.update((byte)(item.folder() ? 'd' : 'f'));
        if (item.folder()) {
            List<Item> children = entries(item, true);
            children.sort(Comparator.comparing(child -> child.name));
            String prior = null;
            for (Item child : children) {
                if (child.name.equals(prior)) throw new IOException("无法唯一识别目录中的同名项目");
                hash.update(checkedName(child.name).getBytes(StandardCharsets.UTF_8));
                hash.update((byte)0);
                hash.update(transferFingerprint(child, depth + 1));
                prior = child.name;
            }
        } else {
            try (InputStream input = openItem(item)) {
                byte[] buffer = new byte[64 * 1024];
                for (int count; (count = input.read(buffer)) != -1;) hash.update(buffer, 0, count);
            }
        }
        return hash.digest();
    }

    private void moveAcrossProviders(List<Item> items, Item parent, Item target) throws IOException {
        for (Item item : items) {
            byte[] original = transferFingerprint(item, 0);
            Item destination = copyToFolder(item, target);
            if (!Arrays.equals(original, transferFingerprint(destination, 0))
                    || !Arrays.equals(original, transferFingerprint(item, 0))) {
                throw new IOException("校验失败，已保留原件与目标副本：" + item.name);
            }
            if (item.file != null) {
                Path recovery = Files.createTempDirectory(parent.file.toPath(), ".xfolder-recovery-");
                try { Files.move(item.file.toPath(), recovery.resolve(item.name)); }
                catch (IOException error) {
                    Files.deleteIfExists(recovery);
                    throw error;
                }
            } else {
                boolean removed = providerSupports(item, DocumentsContract.Document.FLAG_SUPPORTS_REMOVE)
                        ? DocumentsContract.removeDocument(getContentResolver(), item.document, parent.document)
                        : DocumentsContract.deleteDocument(getContentResolver(), item.document);
                if (!removed) throw new IOException("已保存副本，文件提供方拒绝移走原件：" + item.name);
            }
        }
    }

    private void copyItem(Item item, Path destination, int depth) throws IOException {
        if (depth > 128) throw new IOException("文件夹层级过深");
        rejectLocalLink(item);
        if (item.folder()) {
            Files.createDirectory(destination);
            for (Item child : entries(item, true)) copyItem(child, destination.resolve(checkedName(child.name)), depth + 1);
            return;
        }
        try (InputStream data = openItem(item)) {
            Files.copy(data, destination);
        }
    }

    private InputStream openItem(Item item) throws IOException {
        InputStream data = item.file != null ? Files.newInputStream(item.file.toPath()) : getContentResolver().openInputStream(item.document);
        if (data == null) throw new IOException("无法读取所选文件");
        return data;
    }

    private void rejectLocalLink(Item item) throws IOException {
        if (item.file != null && Files.isSymbolicLink(item.file.toPath())) {
            throw new IOException("无法复制此符号链接：" + item.name);
        }
    }

    private void moveLocal(List<Item> items, File target) throws IOException {
        for (Item item : items) {
            File destination = new File(target, checkedName(item.name));
            if (destination.exists()) throw new IOException("同名项目已存在：" + item.name);
            Files.move(item.file.toPath(), destination.toPath());
        }
    }

    private boolean sameProvider(Item left, Item right) {
        return left.document != null && right.document != null
                && left.document.getAuthority().equals(right.document.getAuthority());
    }

    private void rejectProviderDescendant(Item item, Item target) throws IOException {
        if (!item.folder() || !sameProvider(item, target)) return;
        if (Build.VERSION.SDK_INT < 29) throw new IOException("此 Android 版本无法验证文件夹目标");
        if (DocumentsContract.getDocumentId(item.document).equals(DocumentsContract.getDocumentId(target.document))
                || DocumentsContract.isChildDocument(getContentResolver(), item.document, target.document)) {
            throw new IOException("无法操作到该目录的子目录");
        }
    }

    private void moveProviderItems(List<Item> items, Item parent, Item target) throws IOException {
        for (Item item : items) {
            rejectProviderDescendant(item, target);
            rejectProviderConflict(target, item.name, null);
            Uri moved = DocumentsContract.moveDocument(getContentResolver(), item.document, parent.document, target.document);
            if (moved == null) throw new IOException("文件提供方拒绝移动：" + item.name);
            String actual = providerName(moved);
            if (!item.name.equals(actual)) throw new IOException("文件提供方将移动后的项目命名为：" + actual);
        }
    }

    private String checkedName(String name) throws IOException {
        if (name.isEmpty() || name.equals(".") || name.equals("..") || name.contains("/") || name.indexOf(0) >= 0) {
            throw new IOException("请输入单个有效名称");
        }
        return name;
    }

    private interface FileWork { void execute() throws Exception; }
    private interface NamedWork { void execute(String name) throws Exception; }

    private void askName(String title, String initial, NamedWork action) {
        EditText text = new EditText(this);
        text.setSingleLine(true);
        text.setInputType(InputType.TYPE_CLASS_TEXT);
        text.setText(initial);
        text.setSelectAllOnFocus(true);
        AlertDialog prompt = new AlertDialog.Builder(this).setTitle(title).setView(text).setNegativeButton("取消", null)
                .setPositiveButton("确认", (dialog, which) -> {
                    String name = text.getText().toString().trim();
                    runFile(() -> action.execute(checkedName(name)));
                }).create();
        prompt.setOnShowListener(dialog -> {
            text.requestFocus();
            text.selectAll();
        });
        prompt.show();
    }

    private void runFile(FileWork action) {
        if (busy) return;
        busy = true;
        render();
        files.execute(() -> {
            String failure = null;
            try { action.execute(); }
            catch (Exception error) { failure = error.getMessage(); }
            final String message = failure;
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                busy = false;
                render();
                if (message != null) alert(message);
            });
        });
    }

    private Dialog sheet(String title) {
        Dialog sheet = new Dialog(this);
        sheet.requestWindowFeature(Window.FEATURE_NO_TITLE);
        LinearLayout body = vertical();
        body.setId(SHEET_CONTENT);
        body.setPadding(dp(16), dp(12), dp(16), dp(16));
        body.setBackgroundColor(surface);
        body.addView(label(title, 20, foreground));
        sheet.setContentView(body);
        sheet.show();
        Window window = sheet.getWindow();
        if (window != null) {
            window.setGravity(Gravity.BOTTOM);
            window.setLayout(MATCH, WRAP);
        }
        return sheet;
    }

    private LinearLayout vertical() {
        LinearLayout view = new LinearLayout(this);
        view.setOrientation(LinearLayout.VERTICAL);
        return view;
    }
    private Button button(String title, Runnable action) {
        Button button = new Button(this);
        button.setAllCaps(false);
        button.setText(title);
        button.setTextColor(accent);
        button.setOnClickListener(view -> action.run());
        return button;
    }
    private TextView label(String value, float sp, int color) {
        TextView view = new TextView(this);
        view.setText(value);
        view.setTextSize(sp);
        view.setTextColor(color);
        return view;
    }
    private int dp(float dims) { return Math.round(dims * getResources().getDisplayMetrics().density); }
    private void alert(String value) {
        new AlertDialog.Builder(this).setTitle("文件操作").setMessage(value).setPositiveButton("关闭", null).show();
    }
    @Override protected void onDestroy() {
        super.onDestroy();
        files.shutdown();
    }
}
