package main

func init() {
	registerPlugin(appPlugin{
		appType:     appType{"filebrowser", "File Browser", "数据", 80, "folder", "检查文件管理器入口，打开已有的文件库。", "https://github.com/filebrowser/filebrowser", "", "", "", ""},
		order:       110,
		recommended: true,
	})
}
