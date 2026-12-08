package browser

import "os"

func systemHidden(os.FileInfo) bool { return false }
