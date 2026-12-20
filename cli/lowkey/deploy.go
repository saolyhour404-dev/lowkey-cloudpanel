package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var zipSkipDirs = map[string]bool{
	".git": true, "node_modules": true, ".next": true, ".nuxt": true, "vendor": true, "target": true,
	".venv": true, "venv": true, "__pycache__": true, ".idea": true, ".vscode": true, ".lowkey": true,
	".turbo": true, ".cache": true, ".terraform": true, "coverage": true,
}

const maxZipBytes = 500 << 20

// zipDirectory packs dir into a ZIP archive at dest, skipping build/VCS directories.
func zipDirectory(dir, dest string) (int64, int, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return 0, 0, err
	}
	if st, err := os.Stat(absDir); err != nil || !st.IsDir() {
		return 0, 0, fmt.Errorf("%s is not a directory", dir)
	}
	f, err := os.Create(dest)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	var total int64
	count := 0
	err = filepath.WalkDir(absDir, func(path string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if path == absDir {
			return nil
		}
		rel, rerr := filepath.Rel(absDir, path)
		if rerr != nil {
			return rerr
		}
		name := d.Name()
		if d.IsDir() {
			if zipSkipDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic links cannot be uploaded (%s); remove or replace it with a regular file", filepath.ToSlash(rel))
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		if !info.Mode().IsRegular() {
			return nil // skip sockets, devices, pipes
		}
		if count >= 20000 {
			return errors.New("too many files (limit 20000); add a .lowkeyignore or deploy from Git instead")
		}
		total += info.Size()
		if total > maxZipBytes {
			return errors.New("directory exceeds the 500 MB upload limit; deploy from Git instead")
		}
		hdr, herr := zip.FileInfoHeader(info)
		if herr != nil {
			return herr
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		w, werr := zw.CreateHeader(hdr)
		if werr != nil {
			return werr
		}
		src, oerr := os.Open(path)
		if oerr != nil {
			return oerr
		}
		_, cerr := io.Copy(w, src)
		_ = src.Close()
		if cerr != nil {
			return cerr
		}
		count++
		return nil
	})
	if err != nil {
		_ = zw.Close()
		return 0, 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, 0, err
	}
	if count == 0 {
		return 0, 0, errors.New("directory contains no files to deploy")
	}
	return total, count, nil
}

func containsIgnoreCase(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func cmdDeploy() *cobra.Command {
	var appRef, projectRef, name, buildMethod string
	var port int
	var noWait bool
	cmd := &cobra.Command{
		Use:   "deploy [directory]",
		Short: "Upload a local directory and deploy it (CLI deployment)",
		Long: `Packages a local directory as a ZIP archive, uploads it to an application and starts a deployment.

Examples:
  lowkey deploy . --app 5d3f…                       # redeploy an existing application
  lowkey deploy . --project my-project --name "API" # create (or reuse) an upload-based application
  lowkey deploy ./dist --app my-project/landing     # project-slug/app-slug resolution`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			client := newAPIClient(cfg)
			if err := client.requireAuth(); err != nil {
				return err
			}
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			appID, appName, err := resolveDeployTarget(client, appRef, projectRef, name, port, buildMethod)
			if err != nil {
				return err
			}
			tmp, err := os.CreateTemp("", "lowkey-deploy-*.zip")
			if err != nil {
				return err
			}
			tmpPath := tmp.Name()
			_ = tmp.Close()
			defer func() { _ = os.Remove(tmpPath) }()
			fmt.Printf("Packaging %s…\n", dir)
			size, count, err := zipDirectory(dir, tmpPath)
			if err != nil {
				return err
			}
			fmt.Printf("Uploading %d files (%.1f KB) to %s…\n", count, float64(size)/1024, appName)
			resp, err := client.uploadSource(appID, tmpPath, true)
			if err != nil {
				return err
			}
			dep, _ := resp["deployment"].(map[string]any)
			depID, _ := dep["id"].(string)
			if depID == "" {
				fmt.Printf("Uploaded source, but no deployment was started: %v\n", resp["deploy_error"])
				return nil
			}
			fmt.Printf("Deployment %s queued.\n", depID)
			if noWait {
				return nil
			}
			return followDeployment(client, depID)
		},
	}
	cmd.Flags().StringVar(&appRef, "app", "", "application UUID, project/app slugs or name")
	cmd.Flags().StringVar(&projectRef, "project", "", "project name or slug (creates or reuses an upload application)")
	cmd.Flags().StringVar(&name, "name", "", "application name (with --project)")
	cmd.Flags().IntVar(&port, "port", 3000, "application port for newly created applications")
	cmd.Flags().StringVar(&buildMethod, "build-method", "auto", "build method for newly created applications (auto, dockerfile, buildpack, railpack, nixpacks)")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "do not wait for the deployment to finish")
	return cmd
}

func slugifyName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	lastDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "app"
	}
	return out
}

func resolveDeployTarget(client *apiClient, appRef, projectRef, name string, port int, buildMethod string) (string, string, error) {
	if appRef != "" {
		// Direct UUID lookup.
		var d struct {
			Application struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"application"`
		}
		if err := client.do("GET", "/api/v1/applications/"+appRef, nil, &d); err == nil && d.Application.ID != "" {
			return d.Application.ID, d.Application.Name, nil
		}
		// project/app slug or search by name.
		projectSlug, appSlug := "", appRef
		if i := strings.Index(appRef, "/"); i > 0 {
			projectSlug, appSlug = appRef[:i], appRef[i+1:]
		}
		var projects struct {
			Projects []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
				Slug string `json:"slug"`
			} `json:"projects"`
		}
		if err := client.do("GET", "/api/v1/projects", nil, &projects); err != nil {
			return "", "", err
		}
		for _, p := range projects.Projects {
			if projectSlug != "" && p.Slug != projectSlug {
				continue
			}
			var list struct {
				Applications []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
					Slug string `json:"slug"`
				} `json:"applications"`
			}
			if err := client.do("GET", "/api/v1/applications?project_id="+p.ID, nil, &list); err != nil {
				continue
			}
			for _, a := range list.Applications {
				if a.Slug == appSlug || a.ID == appSlug || strings.EqualFold(a.Name, appSlug) {
					return a.ID, a.Name, nil
				}
			}
		}
		return "", "", fmt.Errorf("application %q not found (pass --project and --name to create one)", appRef)
	}
	if projectRef == "" || name == "" {
		return "", "", errors.New("pass --app <application>, or --project <project> --name <name>")
	}
	var projects struct {
		Projects []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Slug string `json:"slug"`
		} `json:"projects"`
	}
	if err := client.do("GET", "/api/v1/projects", nil, &projects); err != nil {
		return "", "", err
	}
	projectID := ""
	for _, p := range projects.Projects {
		if p.Slug == projectRef || strings.EqualFold(p.Name, projectRef) || p.ID == projectRef {
			projectID = p.ID
			break
		}
	}
	if projectID == "" {
		// Create the project on demand.
		var created struct {
			Project struct {
				ID string `json:"id"`
			} `json:"project"`
		}
		if err := client.do("POST", "/api/v1/projects", map[string]any{"name": projectRef}, &created); err != nil {
			return "", "", fmt.Errorf("project %q not found and could not be created: %w", projectRef, err)
		}
		projectID = created.Project.ID
		fmt.Printf("Created project %q.\n", projectRef)
	}
	var list struct {
		Applications []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Slug       string `json:"slug"`
			SourceType string `json:"source_type"`
		} `json:"applications"`
	}
	if err := client.do("GET", "/api/v1/applications?project_id="+projectID, nil, &list); err != nil {
		return "", "", err
	}
	wantSlug := slugifyName(name)
	for _, a := range list.Applications {
		if a.Slug == wantSlug && (a.SourceType == "upload" || a.SourceType == "cli") {
			fmt.Printf("Using existing application %q.\n", a.Name)
			return a.ID, a.Name, nil
		}
	}
	var created struct {
		Application struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"application"`
	}
	body := map[string]any{
		"project_id": projectID, "name": name, "source_type": "upload", "build_method": buildMethod, "port": port,
	}
	if err := client.do("POST", "/api/v1/applications", body, &created); err != nil {
		return "", "", fmt.Errorf("create application: %w", err)
	}
	fmt.Printf("Created application %q.\n", created.Application.Name)
	return created.Application.ID, created.Application.Name, nil
}

func followDeployment(client *apiClient, depID string) error {
	fmt.Println("Waiting for deployment…")
	printed := 0
	lastStatus := ""
	deadline := time.Now().Add(60 * time.Minute)
	for {
		var d struct {
			Deployment struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"deployment"`
			Logs string `json:"logs"`
		}
		if err := client.do("GET", "/api/v1/deployments/"+depID, nil, &d); err != nil {
			return err
		}
		if len(d.Logs) > printed {
			fmt.Print(d.Logs[printed:])
			printed = len(d.Logs)
		}
		if d.Deployment.Status != lastStatus {
			lastStatus = d.Deployment.Status
		}
		switch d.Deployment.Status {
		case "running":
			fmt.Println("Deployment succeeded.")
			return nil
		case "failed", "cancelled":
			msg := d.Deployment.Error
			if msg == "" {
				msg = "deployment " + d.Deployment.Status
			}
			return fmt.Errorf("%s", msg)
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for the deployment")
		}
		time.Sleep(1200 * time.Millisecond)
	}
}

func cmdApps() *cobra.Command {
	apps := &cobra.Command{Use: "apps", Short: "Manage applications"}
	list := &cobra.Command{
		Use:   "list",
		Short: "List applications",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			client := newAPIClient(cfg)
			if err := client.requireAuth(); err != nil {
				return err
			}
			var out struct {
				Applications []struct {
					ID          string  `json:"id"`
					Name        string  `json:"name"`
					ProjectName string  `json:"project_name"`
					Status      string  `json:"status"`
					NodeName    *string `json:"node_name"`
					Domains     int     `json:"domain_count"`
				} `json:"applications"`
			}
			if err := client.do("GET", "/api/v1/applications", nil, &out); err != nil {
				return err
			}
			if len(out.Applications) == 0 {
				fmt.Println("No applications found.")
				return nil
			}
			fmt.Printf("%-36s  %-22s  %-18s  %-10s  %s\n", "ID", "NAME", "PROJECT", "STATUS", "NODE")
			for _, a := range out.Applications {
				fmt.Printf("%-36s  %-22s  %-18s  %-10s  %s\n", a.ID, truncate(a.Name, 22), truncate(a.ProjectName, 18), a.Status, firstNonEmptyStr(deref(a.NodeName), "-"))
			}
			return nil
		},
	}
	apps.AddCommand(list)
	return apps
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}
