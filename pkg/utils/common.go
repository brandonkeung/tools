package utils

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kagent-dev/tools/internal/cmd"
	"github.com/kagent-dev/tools/internal/commands"
	"github.com/kagent-dev/tools/internal/logger"
	"github.com/kagent-dev/tools/internal/security"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// KubeConfigManager manages kubeconfig path with thread safety
type KubeConfigManager struct {
	mu             sync.RWMutex
	kubeconfigPath string
}

// globalKubeConfigManager is the singleton instance
var globalKubeConfigManager = &KubeConfigManager{}

// SetKubeconfig sets the global kubeconfig path in a thread-safe manner
func SetKubeconfig(path string) {
	globalKubeConfigManager.mu.Lock()
	defer globalKubeConfigManager.mu.Unlock()

	globalKubeConfigManager.kubeconfigPath = path
	logger.Get().Info("Setting shared kubeconfig", "path", path)
}

// GetKubeconfig returns the global kubeconfig path in a thread-safe manner
func GetKubeconfig() string {
	globalKubeConfigManager.mu.RLock()
	defer globalKubeConfigManager.mu.RUnlock()

	return globalKubeConfigManager.kubeconfigPath
}

// AddKubeconfigArgs adds kubeconfig arguments to command args if configured
func AddKubeconfigArgs(args []string) []string {
	kubeconfigPath := GetKubeconfig()
	if kubeconfigPath != "" {
		return append([]string{"--kubeconfig", kubeconfigPath}, args...)
	}
	return args
}

// shellTool provides shell command execution functionality
type shellParams struct {
	Command string `json:"command" description:"The shell command to execute"`
}

func shellTool(ctx context.Context, params shellParams) (string, error) {
	// Split command into parts (basic implementation)
	parts := strings.Fields(params.Command)
	if len(parts) == 0 {
		return "", fmt.Errorf("empty command")
	}

	cmd := parts[0]
	args := parts[1:]

	return commands.NewCommandBuilder(cmd).WithArgs(args...).Execute(ctx)
}

func handleShellTool(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	command := mcp.ParseString(request, "command", "")
	if command == "" {
		return mcp.NewToolResultError("command parameter is required"), nil
	}

	result, err := shellTool(ctx, shellParams{Command: command})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	return mcp.NewToolResultText(result), nil
}

// handleGetCurrentDateTimeTool provides datetime functionality for both MCP and testing
func handleGetCurrentDateTimeTool(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	// Returns the current date and time in ISO 8601 format (RFC3339)
	// This matches the Python implementation: datetime.datetime.now().isoformat()
	now := time.Now()
	return mcp.NewToolResultText(now.Format(time.RFC3339)), nil
}

// listFilesTool provides directory listing functionality
type listFilesParams struct {
	Path string `json:"path" description:"The directory path to list"`
	All  bool   `json:"all" description:"Show hidden files"`
	Long bool   `json:"long" description:"Use long listing format"`
}

func listFilesTool(ctx context.Context, params listFilesParams) (string, error) {
	path := params.Path
	if path == "" {
		path = "."
	}

	if err := security.ValidateFilePath(path); err != nil {
		return "", err
	}

	args := make([]string, 0, 3)
	if params.Long {
		args = append(args, "-l")
	}
	if params.All {
		args = append(args, "-a")
	}
	args = append(args, path)

	return commands.NewCommandBuilder("ls").WithArgs(args...).Execute(ctx)
}

func handleListFilesTool(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	path := mcp.ParseString(request, "path", ".")
	all := mcp.ParseBoolean(request, "all", false)
	long := mcp.ParseBoolean(request, "long", false)

	result, err := listFilesTool(ctx, listFilesParams{Path: path, All: all, Long: long})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	return mcp.NewToolResultText(result), nil
}

// grepFileTool provides file content search functionality
type grepFileParams struct {
	Pattern    string `json:"pattern" description:"The pattern to search for"`
	Path       string `json:"path" description:"The file or directory path to search"`
	Recursive  bool   `json:"recursive" description:"Search directories recursively"`
	IgnoreCase bool   `json:"ignore_case" description:"Ignore case when matching"`
	LineNumber bool   `json:"line_number" description:"Prefix matches with line numbers"`
}

// exitCoder is implemented by *exec.ExitError; declared locally so tests can
// simulate exit codes without spawning real processes.
type exitCoder interface {
	ExitCode() int
}

func grepFileTool(ctx context.Context, params grepFileParams) (string, error) {
	if params.Pattern == "" {
		return "", fmt.Errorf("empty pattern")
	}

	if err := security.ValidateFilePath(params.Path); err != nil {
		return "", err
	}

	args := make([]string, 0, 5)
	if params.Recursive {
		args = append(args, "-r")
	}
	if params.IgnoreCase {
		args = append(args, "-i")
	}
	if params.LineNumber {
		args = append(args, "-n")
	}
	args = append(args, params.Pattern, params.Path)

	// Called directly (rather than via commands.CommandBuilder) because grep's
	// exit code 1 means "no matches" rather than a failure, and the builder
	// discards command output whenever the process exits non-zero.
	output, err := cmd.GetShellExecutor(ctx).Exec(ctx, "grep", args...)
	if err != nil {
		var exitErr exitCoder
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "no matches found", nil
		}
		return "", fmt.Errorf("grep failed: %w: %s", err, strings.TrimSpace(string(output)))
	}

	return string(output), nil
}

func handleGrepFileTool(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	pattern := mcp.ParseString(request, "pattern", "")
	if pattern == "" {
		return mcp.NewToolResultError("pattern parameter is required"), nil
	}

	path := mcp.ParseString(request, "path", "")
	if path == "" {
		return mcp.NewToolResultError("path parameter is required"), nil
	}

	recursive := mcp.ParseBoolean(request, "recursive", false)
	ignoreCase := mcp.ParseBoolean(request, "ignore_case", false)
	lineNumber := mcp.ParseBoolean(request, "line_number", true)

	result, err := grepFileTool(ctx, grepFileParams{
		Pattern:    pattern,
		Path:       path,
		Recursive:  recursive,
		IgnoreCase: ignoreCase,
		LineNumber: lineNumber,
	})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	return mcp.NewToolResultText(result), nil
}

func RegisterTools(s *server.MCPServer, readOnly bool) {
	logger.Get().Info("RegisterTools initialized")

	// Register shell tool - disabled in read-only mode as it allows arbitrary command execution
	if !readOnly {
		s.AddTool(mcp.NewTool("shell",
			mcp.WithDescription("Execute shell commands"),
			mcp.WithString("command", mcp.Description("The shell command to execute"), mcp.Required()),
		), handleShellTool)
	}

	// Register datetime tool
	s.AddTool(mcp.NewTool("datetime_get_current_time",
		mcp.WithDescription("Returns the current date and time in ISO 8601 format."),
	), handleGetCurrentDateTimeTool)

	// Register list_files tool
	s.AddTool(mcp.NewTool("list_files",
		mcp.WithDescription("Lists files and directories at a given path."),
		mcp.WithString("path", mcp.Description("The directory path to list (defaults to the current directory)")),
		mcp.WithBoolean("all", mcp.Description("Show hidden files (default: false)")),
		mcp.WithBoolean("long", mcp.Description("Use long listing format (default: false)")),
	), handleListFilesTool)

	// Register grep_file tool
	s.AddTool(mcp.NewTool("grep_file",
		mcp.WithDescription("Searches for a pattern within a file or directory using grep."),
		mcp.WithString("pattern", mcp.Description("The pattern to search for"), mcp.Required()),
		mcp.WithString("path", mcp.Description("The file or directory path to search"), mcp.Required()),
		mcp.WithBoolean("recursive", mcp.Description("Search directories recursively (default: false)")),
		mcp.WithBoolean("ignore_case", mcp.Description("Ignore case when matching (default: false)")),
		mcp.WithBoolean("line_number", mcp.Description("Prefix matches with line numbers (default: true)")),
	), handleGrepFileTool)

	// Note: LLM Tool implementation would go here if needed
}
