package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	repository "github.com/mcoder2014/home_server/domain/repository/webprojects"
	service "github.com/mcoder2014/home_server/domain/service/webprojects"
)

func main() {
	path := flag.String("conf", "/etc/home_server/server.yaml", "service configuration")
	owner := flag.Int64("owner", 0, "last completed owner ID")
	after := flag.Int64("after", 0, "last completed project ID")
	apply := flag.Bool("apply", false, "write metadata and search index")
	flag.Parse()
	if err := config.InitGlobalConfig(*path); err != nil {
		fmt.Fprintln(os.Stderr, "configuration unavailable")
		os.Exit(1)
	}
	cfg := config.Global()
	if *apply && cfg.WebProjects.LibraryMode == "" {
		fmt.Fprintln(os.Stderr, "enable index maintenance first")
		os.Exit(1)
	}
	if err := db.InitDatabase(cfg.Mysql.MasterDB); err != nil {
		fmt.Fprintln(os.Stderr, "database unavailable")
		os.Exit(1)
	}
	repo := repository.New()
	processed, titled := 0, 0
	for {
		page, err := repo.LibraryBatch(*owner, *after)
		if err != nil {
			fmt.Fprintln(os.Stderr, "scan failed")
			os.Exit(1)
		}
		if len(page) == 0 {
			break
		}
		for _, p := range page {
			title, err := process(repo, &cfg.WebProjects, p, *apply)
			if err != nil {
				fmt.Fprintf(os.Stderr, "project %d: %v, resume with -owner %d -after %d\n", p.ID, err, *owner, *after)
				os.Exit(1)
			}
			if title.Text != "" {
				titled++
			}
			processed++
			*owner, *after = p.OwnerUserID, p.ID
		}
		fmt.Printf("processed=%d titles=%d owner=%d after=%d apply=%t\n", processed, titled, *owner, *after, *apply)
	}
	fmt.Printf("complete processed=%d titles=%d apply=%t\n", processed, titled, *apply)
}

func process(repo *repository.Repository, conf *config.WebProjectsConfig, p model.WebProject, apply bool) (model.EntryTitle, error) {
	var release *model.WebProjectRelease
	var title model.EntryTitle
	if p.CurrentReleaseID != nil {
		var err error
		release, err = repo.FindRelease(p.ID, *p.CurrentReleaseID)
		if err != nil || release == nil || release.UploadedBy != p.OwnerUserID || release.Status != model.WebProjectReleaseReady {
			return title, fmt.Errorf("invalid release")
		}
		title, err = service.ReleaseTitle(conf, release)
		if err != nil {
			return title, fmt.Errorf("cannot extract title")
		}
	}
	if apply {
		if err := repo.Backfill(p, release, title); err != nil {
			return title, fmt.Errorf("index transaction failed: %w", err)
		}
	}
	return title, nil
}
