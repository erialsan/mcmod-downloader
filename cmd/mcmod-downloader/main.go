package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/erialsan/mcmod-downloader/internal/config"
	"github.com/erialsan/mcmod-downloader/internal/manager"
	"github.com/erialsan/mcmod-downloader/internal/ui"
)

func main() {
	configDirFlag := flag.String("config-dir", "", "設定ファイルを保存するディレクトリ")
	flag.Parse()

	dir, err := config.ResolveDir(*configDirFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "設定ディレクトリの解決に失敗しました: %v\n", err)
		os.Exit(1)
	}

	store := config.NewStore(dir)
	svc, err := manager.NewService(store)
	if err != nil {
		fmt.Fprintf(os.Stderr, "アプリケーションの初期化に失敗しました: %v\n", err)
		os.Exit(1)
	}

	ui.Run(svc)
}
