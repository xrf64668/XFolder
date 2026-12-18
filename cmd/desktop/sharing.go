package main

func (b *Browser) ShareSelected(pane int, revision uint64, rows []int) error {
	paths := make([]string, 0, len(rows))
	for _, row := range rows {
		path, _, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return err
		}
		paths = append(paths, path)
	}
	return shareItemPaths(paths)
}
