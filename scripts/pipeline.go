package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ANSI Color Codes
const (
	colorReset  = "\033[0m"
	colorRed    = "\033[31m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorCyan   = "\033[36m"
	colorBgCyan = "\033[46;30m"
)

var stageDirs = []string{
	"stages/00_ideation",
	"stages/00_ideation/output",
	"stages/01_sprint_planning",
	"stages/01_sprint_planning/output",
	"stages/02_execution",
	"stages/02_execution/output",
	"stages/03_review",
	"stages/03_review/output",
	"docs/Sprints",
}

const (
	planningOutput  = "stages/01_sprint_planning/output"
	backlogDir      = "stages/01_sprint_planning/output/backlog"
	executionOutput = "stages/02_execution/output"
	reviewOutput    = "stages/03_review/output"
	featureBrief    = "stages/00_ideation/output/feature_brief.md"
)

var nonPlanFiles = map[string]bool{
	"rejections.md": true,
}

func main() {
	if len(os.Args) < 2 {
		showHelp()
		os.Exit(0)
	}

	command := os.Args[1]

	switch command {
	case "next":
		cmdNext()
	case "reset":
		cmdReset()
	default:
		showHelp()
		os.Exit(1)
	}
}

func showHelp() {
	fmt.Printf("%s AI Pipeline CLI %s\n\n", colorBgCyan, colorReset)
	fmt.Println("Usage:")
	fmt.Printf("  go run scripts/pipeline.go next     Archive the current sprint of a multi-sprint feature\n")
	fmt.Printf("                                      (keeps feature_brief.md + backlog/ROADMAP.md, ready to plan the next sprint)\n")
	fmt.Printf("  go run scripts/pipeline.go reset    Close the feature: archive everything (plan, logs, review,\n")
	fmt.Printf("                                      roadmap, brief) to docs/Sprints/<sprint>/ and empty the stages\n")
}

func verifyDirs() {
	fmt.Printf("%s[~]%s Verifying that required directories exist...\n", colorCyan, colorReset)
	var missing []string
	for _, dir := range stageDirs {
		if !dirExists(dir) {
			missing = append(missing, dir)
		}
	}

	if len(missing) > 0 {
		fmt.Printf("%s[x] Verification failed!%s\n", colorRed, colorReset)
		fmt.Println("Missing required directories:")
		for _, m := range missing {
			fmt.Printf(" - %s\n", m)
		}
		os.Exit(1)
	}
	fmt.Printf("%s[✓]%s All directories verified successfully.\n", colorGreen, colorReset)
}

func cmdNext() {
	fmt.Printf("%s AI Pipeline — Next Sprint %s\n", colorBgCyan, colorReset)
	verifyDirs()

	if !dirExists(backlogDir) || len(listFiles(backlogDir)) == 0 {
		fmt.Printf("%s[!] Warning: No backlog/ROADMAP.md found. This looks like a single-sprint feature. Use 'reset' to close it instead.%s\n", colorYellow, colorReset)
	}

	archiveSprint(false)

	fmt.Printf("\n%s[✓] Sprint archived. Feature brief and ROADMAP kept.%s\n", colorGreen, colorReset)
	fmt.Printf("    Next step: re-run stage 01_sprint_planning to plan the next roadmap sprint.\n")
}

func cmdReset() {
	fmt.Printf("%s AI Pipeline — Feature Reset %s\n", colorBgCyan, colorReset)
	verifyDirs()

	sprintName, destDir := archiveSprint(true)

	// Archive the backlog (feature is closing)
	fmt.Printf("%s[~]%s Archiving backlog/ROADMAP...\n", colorCyan, colorReset)
	backlogMoved := 0
	if dirExists(backlogDir) {
		for _, file := range listFiles(backlogDir) {
			src := filepath.Join(backlogDir, file)
			dst := filepath.Join(destDir, file)
			if err := moveFile(src, dst); err != nil {
				fmt.Printf("%s[x] Failed to move backlog file %s: %v%s\n", colorRed, file, err, colorReset)
				os.Exit(1)
			}
			fmt.Printf("    Moved %s%s%s\n", colorCyan, src, colorReset)
			backlogMoved++
		}
		// Try to remove backlog directory
		os.Remove(backlogDir)
	}

	if backlogMoved == 0 {
		fmt.Printf("%s[!] No backlog to archive.%s\n", colorYellow, colorReset)
	} else {
		fmt.Printf("%s[✓]%s Archived %d backlog file(s).\n", colorGreen, colorReset, backlogMoved)
	}

	// Preserve the feature brief in the archive, then empty it
	fmt.Printf("%s[~]%s Archiving and emptying feature brief...\n", colorCyan, colorReset)
	briefBytes, err := os.ReadFile(featureBrief)
	if err == nil && len(strings.TrimSpace(string(briefBytes))) > 0 {
		destBrief := filepath.Join(destDir, "feature_brief.md")
		if err := copyFile(featureBrief, destBrief); err != nil {
			fmt.Printf("%s[x] Failed to copy feature_brief.md to archive: %v%s\n", colorRed, err, colorReset)
			os.Exit(1)
		}
		fmt.Printf("    Copied %s%s%s to archive\n", colorCyan, featureBrief, colorReset)
	}

	if err := os.WriteFile(featureBrief, []byte(""), 0644); err != nil {
		fmt.Printf("%s[x] Failed to empty feature brief: %v%s\n", colorRed, err, colorReset)
		os.Exit(1)
	}
	fmt.Printf("%s[✓]%s Emptied %s\n", colorGreen, colorReset, featureBrief)

	fmt.Printf("\n%s[✓] Pipeline reset completed. Full sprint history preserved in %s/%s\n", colorGreen, destDir, colorReset)
}

func archiveSprint(isReset bool) (string, string) {
	planFile := findPlanFile()
	var sprintName string
	if planFile != "" {
		sprintName = strings.TrimSuffix(filepath.Base(planFile), ".md")
	} else {
		sprintName = timestampName()
	}

	destDir := filepath.Join("docs/Sprints", sprintName)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		fmt.Printf("%s[x] Failed to create destination directory %s: %v%s\n", colorRed, destDir, err, colorReset)
		os.Exit(1)
	}

	fmt.Printf("%s[~]%s Archiving sprint artifacts to %s/ ...\n", colorCyan, colorReset, destDir)
	moved := 0

	// Sprint plan + rejections from planning output root
	for _, file := range listFiles(planningOutput) {
		src := filepath.Join(planningOutput, file)
		dst := filepath.Join(destDir, file)
		if err := moveFile(src, dst); err != nil {
			fmt.Printf("%s[x] Failed to move plan file %s: %v%s\n", colorRed, file, err, colorReset)
			os.Exit(1)
		}
		fmt.Printf("    Moved %s%s%s\n", colorCyan, src, colorReset)
		moved++
	}

	// Execution logs
	for _, file := range listFiles(executionOutput) {
		src := filepath.Join(executionOutput, file)
		dst := filepath.Join(destDir, file)
		if err := moveFile(src, dst); err != nil {
			fmt.Printf("%s[x] Failed to move execution file %s: %v%s\n", colorRed, file, err, colorReset)
			os.Exit(1)
		}
		fmt.Printf("    Moved %s%s%s\n", colorCyan, src, colorReset)
		moved++
	}

	// Review report
	for _, file := range listFiles(reviewOutput) {
		src := filepath.Join(reviewOutput, file)
		dst := filepath.Join(destDir, file)
		if err := moveFile(src, dst); err != nil {
			fmt.Printf("%s[x] Failed to move review file %s: %v%s\n", colorRed, file, err, colorReset)
			os.Exit(1)
		}
		fmt.Printf("    Moved %s%s%s\n", colorCyan, src, colorReset)
		moved++
	}

	if moved == 0 {
		fmt.Printf("%s[!] No sprint artifacts found to archive.%s\n", colorYellow, colorReset)
	} else {
		fmt.Printf("%s[✓]%s Archived %d file(s) to %s/\n", colorGreen, colorReset, moved, destDir)
	}

	return sprintName, destDir
}

func findPlanFile() string {
	files := listFiles(planningOutput)
	var planCandidates []string
	for _, f := range files {
		if strings.HasSuffix(f, ".md") && !nonPlanFiles[f] {
			planCandidates = append(planCandidates, f)
		}
	}

	if len(planCandidates) == 1 {
		return planCandidates[0]
	}
	return ""
}

func listFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var files []string
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			files = append(files, entry.Name())
		}
	}
	return files
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return info.IsDir()
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return !info.IsDir()
}

func timestampName() string {
	t := time.Now()
	return fmt.Sprintf("sprint_%d%02d%02d-%02d%02d", t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute())
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	if err != nil {
		return err
	}
	return out.Sync()
}

func moveFile(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	// Fallback to copy and delete if Rename fails (e.g. cross-filesystem boundary)
	err = copyFile(src, dst)
	if err != nil {
		return err
	}
	return os.Remove(src)
}
