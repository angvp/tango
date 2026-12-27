package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/angvp/tango/internal/migrationsource"
	"github.com/angvp/tango/internal/schemaattr"
	"github.com/angvp/tango/migration"
)

// Runner executes an external command.
type Runner interface {
	Run(ctx context.Context, dir string, name string, args []string, stdout io.Writer, stderr io.Writer) error
}

// ExecRunner runs commands with os/exec.
type ExecRunner struct{}

// Run executes name with args in dir, wiring stdout and stderr through.
func (ExecRunner) Run(ctx context.Context, dir string, name string, args []string, stdout io.Writer, stderr io.Writer) error {
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = dir
	command.Stdout = stdout
	command.Stderr = stderr
	command.Stdin = os.Stdin
	return command.Run()
}

// Run executes the tango CLI and returns a process-style exit code.
func Run(ctx context.Context, args []string, dir string, stdout io.Writer, stderr io.Writer, runner Runner) int {
	if runner == nil {
		runner = ExecRunner{}
	}

	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		printUsage(stdout)
		return 0
	}

	switch args[0] {
	case "run":
		return runGo(ctx, runner, dir, stdout, stderr, append([]string{"run", "."}, args[1:]...))
	case "check":
		return runGo(ctx, runner, dir, stdout, stderr, append([]string{"run", ".", "-check"}, args[1:]...))
	case "makemigrations":
		return makeMigrations(ctx, runner, dir, args[1:], stdout, stderr)
	case "newproject":
		return newProject(ctx, runner, dir, args[1:], stdout, stderr)
	case "newapp":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "tango newapp: an app name is required")
			return 2
		}
		return newApp(dir, args[1], stdout, stderr)
	case "tui":
		return tui(ctx, runner, dir, stdout, stderr, isInteractiveTerminal, nil)
	case "shell":
		return shellCommand(ctx, runner, dir, args[1:], stdout, stderr)
	case "migrate":
		if len(args) > 1 && args[1] == "down" {
			return runGo(ctx, runner, dir, stdout, stderr, append([]string{"run", ".", "-migrate", "-down"}, args[2:]...))
		}
		return runGo(ctx, runner, dir, stdout, stderr, append([]string{"run", ".", "-migrate"}, args[1:]...))
	case "openapi":
		return openAPICommand(ctx, runner, dir, args[1:], stdout, stderr)
	case "admin":
		return adminCommand(ctx, runner, dir, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runGo(ctx context.Context, runner Runner, dir string, stdout io.Writer, stderr io.Writer, args []string) int {
	if err := runner.Run(ctx, dir, "go", args, stdout, stderr); err != nil {
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return exitError.ExitCode()
		}
		fmt.Fprintf(stderr, "tango: %v\n", err)
		return 1
	}

	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, `Usage:
  tango run [args...]      Run the current Go app with go run .
  tango check [args...]    Run the current Go app with -check
  tango makemigrations [--name <name>] [--rename <app.Model.Field=NewField>]...
                     [--rename <app.Model=NewModel>]... [--allow-drop <app.Model[.Field]>]...
                           Generate a migration from current model metadata;
                           --rename keeps a renamed field's or model's data,
                           and each model or field it drops needs its own --allow-drop
  tango makemigrations --data <app.name>
                           Write an empty migration for a change to rows, to fill in by hand
  tango openapi [-o <file>]
                           Print the app's OpenAPI document (needs openapi.New or Dev in
                           InstalledApps); -o writes it to a file
  tango migrate            Apply pending migrations (go run . -migrate)
  tango migrate down       Roll back the last applied migration
  tango newproject [--dialect=sqlite|postgres|mysql] [--no-admin] <name>
                           Scaffold a new runnable project
  tango newapp <name>      Scaffold a new app stub in the current project
  tango tui                Open a status dashboard (falls back to plain text)
  tango shell [-c EXPR] [--readonly]
                           Open a Go console on the project's models and database
                           (needs the project's shell/main.go)
  tango admin create <username> [--no-staff] [--no-superuser]
                                          Create an admin account (password via stdin or TANGO_ADMIN_PASSWORD);
                                          defaults to staff+superuser access
  tango admin resetpassword <username>   Reset an admin account's password (stdin or TANGO_ADMIN_PASSWORD)
  tango admin deactivate <username>      Deactivate an admin account
  tango admin grant-staff <username>     Grant staff access (can access the admin panel)
  tango admin revoke-staff <username>    Revoke staff access
  tango admin grant-superuser <username> Grant superuser access (reserved; no effect yet)
  tango admin revoke-superuser <username> Revoke superuser access
`)
}

func adminCommand(ctx context.Context, runner Runner, dir string, args []string, stdout io.Writer, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "tango admin: usage: tango admin <verb> <username>")
		return 2
	}

	verb, username := args[0], args[1]
	if verb == "create" {
		flags := []string{"run", ".", "-tango-admin-create=" + username}
		for _, extra := range args[2:] {
			switch extra {
			case "--no-staff":
				flags = append(flags, "-tango-admin-no-staff")
			case "--no-superuser":
				flags = append(flags, "-tango-admin-no-superuser")
			default:
				fmt.Fprintf(stderr, "tango admin create: unknown flag %q (want --no-staff or --no-superuser)\n", extra)
				return 2
			}
		}
		return runGo(ctx, runner, dir, stdout, stderr, flags)
	}

	var flagName string
	switch verb {
	case "resetpassword":
		flagName = "-tango-admin-resetpassword"
	case "deactivate":
		flagName = "-tango-admin-deactivate"
	case "grant-staff":
		flagName = "-tango-admin-grant-staff"
	case "revoke-staff":
		flagName = "-tango-admin-revoke-staff"
	case "grant-superuser":
		flagName = "-tango-admin-grant-superuser"
	case "revoke-superuser":
		flagName = "-tango-admin-revoke-superuser"
	default:
		fmt.Fprintf(stderr, "tango admin: unknown subcommand %q (want create, resetpassword, deactivate, grant-staff, revoke-staff, grant-superuser, or revoke-superuser)\n", verb)
		return 2
	}

	if len(args) > 2 {
		fmt.Fprintf(stderr, "tango admin %s: unexpected arguments: %s (only create accepts flags)\n", verb, strings.Join(args[2:], " "))
		return 2
	}

	return runGo(ctx, runner, dir, stdout, stderr, []string{"run", ".", flagName + "=" + username})
}

func makeMigrations(ctx context.Context, runner Runner, dir string, args []string, stdout io.Writer, stderr io.Writer) int {
	flags := flag.NewFlagSet("makemigrations", flag.ContinueOnError)
	flags.SetOutput(stderr)
	explicitName := flags.String("name", "", "use a descriptive migration name")
	var renames, allowDrops stringList
	flags.Var(&renames, "rename", "keep a renamed field's or model's data: app.Model.Field=NewField or app.Model=NewModel; repeat for each")
	flags.Var(&allowDrops, "allow-drop", "allow dropping one model (app.Model) or field (app.Model.Field) and its data; repeat for each")
	data := flags.String("data", "", "write an empty data migration, as app.name, and generate nothing else")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintf(stderr, "tango makemigrations: unexpected arguments: %s\n", strings.Join(flags.Args(), " "))
		return 2
	}

	nameProvided, dataProvided := false, false
	flags.Visit(func(current *flag.Flag) {
		nameProvided = nameProvided || current.Name == "name"
		dataProvided = dataProvided || current.Name == "data"
	})
	if dataProvided {
		if flags.NFlag() > 1 {
			fmt.Fprintln(stderr, "tango makemigrations: --data takes no other flag; generate schema changes in a run of their own")
			return 2
		}
		return makeDataMigration(dir, *data, stdout, stderr)
	}
	var sanitizedName string
	if nameProvided {
		var err error
		sanitizedName, err = sanitizeMigrationName(*explicitName)
		if err != nil {
			fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
			return 2
		}
	}

	warnOldLibrary(dir, stderr)
	if err := migrationsource.RepairReferences(dir); err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}
	models, err := dumpModels(ctx, runner, dir, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}

	existing, err := migrationsource.Load(dir)
	if err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}

	// Refuse before anything is generated: a conflict here is a merge that
	// needs a renumber, and generating the next number on top of it would
	// only hide the collision.
	if err := migration.Validate(existing); err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}

	state, err := migration.Replay(existing)
	if err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}

	renameMappings, err := parseRenames(renames)
	if err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 2
	}
	changes, err := migration.DiffModels(models, state, renameMappings...)
	if err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}
	if err := checkDrops(changes, allowDrops); err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}
	// Encode every change before writing any file, so a step that cannot be
	// written fails the run with nothing on disk rather than after another
	// app's file is already there.
	if err := migrationsource.Validate(changes); err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}
	if len(changes) == 0 {
		fmt.Fprintln(stdout, "no changes detected")
		return 0
	}

	// One file per app: each element of changes is already one app's
	// Migration (Diff groups by app), so each gets its own sequential
	// name and its own file rather than sharing one name/file across
	// apps.
	for _, change := range changes {
		sequence, err := nextMigrationSequence(dir)
		if err != nil {
			fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
			return 1
		}

		var name, filename string
		if nameProvided {
			name, filename, err = explicitMigrationTarget(dir, sequence, sanitizedName)
		} else {
			name, filename, err = autoMigrationTarget(dir, sequence, time.Now().UTC())
		}
		if err != nil {
			fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
			return 1
		}
		change.Name = name

		if err := migrationsource.WriteFile(filename, migrationsource.VarName(name), []migration.Migration{change}); err != nil {
			fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
			return 1
		}

		rel, err := filepath.Rel(dir, filename)
		if err != nil {
			rel = filename
		}
		fmt.Fprintf(stdout, "created %s\n", filepath.ToSlash(rel))
	}

	if err := migrationsource.RegenerateAggregate(dir); err != nil {
		fmt.Fprintf(stderr, "tango makemigrations: %v\n", err)
		return 1
	}
	return 0
}

func dumpModels(ctx context.Context, runner Runner, dir string, stderr io.Writer) ([]migration.Model, error) {
	var stdout bytes.Buffer
	if err := runner.Run(ctx, dir, "go", []string{"run", ".", "-tango-dump-models", schemaattr.HandshakeArg, schemaattr.CompositeHandshakeArg, schemaattr.DecimalHandshakeArg}, &stdout, stderr); err != nil {
		return nil, err
	}

	var models []migration.Model
	if err := json.Unmarshal(stdout.Bytes(), &models); err != nil {
		return nil, fmt.Errorf("decode model manifest: %w", err)
	}
	return models, nil
}

var (
	migrationPrefixPattern      = regexp.MustCompile(`^(\d{4})_.*\.go$`)
	invalidMigrationNamePattern = regexp.MustCompile(`[^a-z0-9_]`)
	migrationUnderscorePattern  = regexp.MustCompile(`_+`)
)

func nextMigrationSequence(dir string) (int, error) {
	migrationsDir := filepath.Join(dir, "migrations")
	if err := os.MkdirAll(migrationsDir, 0o755); err != nil {
		return 0, err
	}

	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.go"))
	if err != nil {
		return 0, err
	}

	maxPrefix := 0
	for _, file := range files {
		match := migrationPrefixPattern.FindStringSubmatch(filepath.Base(file))
		if len(match) != 2 {
			continue
		}
		var prefix int
		if _, err := fmt.Sscanf(match[1], "%d", &prefix); err != nil {
			return 0, err
		}
		if prefix > maxPrefix {
			maxPrefix = prefix
		}
	}

	return maxPrefix + 1, nil
}

func autoMigrationTarget(dir string, sequence int, now time.Time) (string, string, error) {
	for attempt := 0; attempt < 5; attempt++ {
		timestamp := now.Add(time.Duration(attempt) * time.Second).UTC().Format("20060102150405")
		name := fmt.Sprintf("%04d_auto_%s", sequence, timestamp)
		filename := filepath.Join(dir, "migrations", name+".go")
		if _, err := os.Stat(filename); errors.Is(err, os.ErrNotExist) {
			return name, filename, nil
		} else if err != nil {
			return "", "", fmt.Errorf("check migration file %q: %w", filename, err)
		}
	}

	return "", "", fmt.Errorf("could not create an automatic migration for sequence %04d: all 5 timestamp candidates already exist", sequence)
}

func explicitMigrationTarget(dir string, sequence int, suffix string) (string, string, error) {
	name := fmt.Sprintf("%04d_%s", sequence, suffix)
	filename := filepath.Join(dir, "migrations", name+".go")
	if _, err := os.Stat(filename); err == nil {
		return "", "", fmt.Errorf("migration file %q already exists; choose a different --name", filename)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", fmt.Errorf("check migration file %q: %w", filename, err)
	}
	return name, filename, nil
}

func sanitizeMigrationName(input string) (string, error) {
	normalized := strings.ToLower(input)
	normalized = strings.NewReplacer(" ", "_", "-", "_").Replace(normalized)
	if invalid := invalidMigrationNamePattern.FindString(normalized); invalid != "" {
		return "", fmt.Errorf("invalid migration name %q: character %q is not allowed; use letters, numbers, spaces, hyphens, or underscores", input, invalid)
	}
	normalized = migrationUnderscorePattern.ReplaceAllString(normalized, "_")
	normalized = strings.Trim(normalized, "_")
	if normalized == "" {
		return "", fmt.Errorf("invalid migration name %q: name is empty after sanitization", input)
	}
	return normalized, nil
}
