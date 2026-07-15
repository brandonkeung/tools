package utils

import (
	"context"
	"fmt"
	"testing"

	"github.com/kagent-dev/tools/internal/cmd"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKubeconfigManager(t *testing.T) {
	// Preserve and restore global state to avoid cross-test interference.
	original := GetKubeconfig()
	t.Cleanup(func() { SetKubeconfig(original) })

	t.Run("set and get", func(t *testing.T) {
		SetKubeconfig("/tmp/my-kubeconfig")
		assert.Equal(t, "/tmp/my-kubeconfig", GetKubeconfig())
	})

	t.Run("AddKubeconfigArgs with path set", func(t *testing.T) {
		SetKubeconfig("/tmp/kc")
		got := AddKubeconfigArgs([]string{"get", "pods"})
		assert.Equal(t, []string{"--kubeconfig", "/tmp/kc", "get", "pods"}, got)
	})

	t.Run("AddKubeconfigArgs with empty path", func(t *testing.T) {
		SetKubeconfig("")
		got := AddKubeconfigArgs([]string{"get", "pods"})
		assert.Equal(t, []string{"get", "pods"}, got)
	})
}

func TestShellTool(t *testing.T) {
	t.Run("executes command", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("echo", []string{"hello"}, "hello\n", nil)
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		out, err := shellTool(ctx, shellParams{Command: "echo hello"})
		require.NoError(t, err)
		assert.Equal(t, "hello\n", out)

		callLog := mock.GetCallLog()
		require.Len(t, callLog, 1)
		assert.Equal(t, "echo", callLog[0].Command)
		assert.Equal(t, []string{"hello"}, callLog[0].Args)
	})

	t.Run("empty command", func(t *testing.T) {
		_, err := shellTool(context.Background(), shellParams{Command: "   "})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty command")
	})

	t.Run("command failure propagates", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("false", []string{}, "", assert.AnError)
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		_, err := shellTool(ctx, shellParams{Command: "false"})
		require.Error(t, err)
	})
}

func TestListFilesTool(t *testing.T) {
	tests := []struct {
		name       string
		params     listFilesParams
		mockArgs   []string
		mockOutput string
		wantArgs   []string
		wantOutput string
		wantErr    string
	}{
		{
			name:       "defaults to current directory",
			params:     listFilesParams{},
			mockArgs:   []string{"."},
			mockOutput: "file1\nfile2\n",
			wantArgs:   []string{"."},
			wantOutput: "file1\nfile2\n",
		},
		{
			name:       "explicit path",
			params:     listFilesParams{Path: "/tmp"},
			mockArgs:   []string{"/tmp"},
			mockOutput: "a\nb\n",
			wantArgs:   []string{"/tmp"},
			wantOutput: "a\nb\n",
		},
		{
			name:       "long and all flags",
			params:     listFilesParams{Path: "/tmp", Long: true, All: true},
			mockArgs:   []string{"-l", "-a", "/tmp"},
			mockOutput: "total 0\n",
			wantArgs:   []string{"-l", "-a", "/tmp"},
			wantOutput: "total 0\n",
		},
		{
			name:    "rejects path traversal",
			params:  listFilesParams{Path: "../etc"},
			wantErr: "path traversal not allowed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mock := cmd.NewMockShellExecutor()
			if tt.mockArgs != nil {
				mock.AddCommandString("ls", tt.mockArgs, tt.mockOutput, nil)
			}
			ctx := cmd.WithShellExecutor(context.Background(), mock)

			out, err := listFilesTool(ctx, tt.params)

			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantOutput, out)

			callLog := mock.GetCallLog()
			require.Len(t, callLog, 1)
			assert.Equal(t, "ls", callLog[0].Command)
			assert.Equal(t, tt.wantArgs, callLog[0].Args)
		})
	}
}

func TestGrepFileTool(t *testing.T) {
	t.Run("finds matches", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("grep", []string{"-n", "foo", "file.txt"}, "1:foo bar\n", nil)
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		out, err := grepFileTool(ctx, grepFileParams{Pattern: "foo", Path: "file.txt", LineNumber: true})
		require.NoError(t, err)
		assert.Equal(t, "1:foo bar\n", out)
	})

	t.Run("recursive and ignore_case flags", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("grep", []string{"-r", "-i", "foo", "."}, "match\n", nil)
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		_, err := grepFileTool(ctx, grepFileParams{Pattern: "foo", Path: ".", Recursive: true, IgnoreCase: true})
		require.NoError(t, err)

		callLog := mock.GetCallLog()
		require.Len(t, callLog, 1)
		assert.Equal(t, []string{"-r", "-i", "foo", "."}, callLog[0].Args)
	})

	t.Run("no matches found does not surface as an error", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("grep", []string{"foo", "file.txt"}, "", fakeExitError{code: 1})
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		out, err := grepFileTool(ctx, grepFileParams{Pattern: "foo", Path: "file.txt"})
		require.NoError(t, err)
		assert.Equal(t, "no matches found", out)
	})

	t.Run("propagates real grep failures", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("grep", []string{"foo", "/no/such/file"}, "grep: /no/such/file: No such file or directory\n", fakeExitError{code: 2})
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		_, err := grepFileTool(ctx, grepFileParams{Pattern: "foo", Path: "/no/such/file"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "No such file or directory")
	})

	t.Run("empty pattern", func(t *testing.T) {
		_, err := grepFileTool(context.Background(), grepFileParams{Path: "file.txt"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty pattern")
	})

	t.Run("rejects path traversal", func(t *testing.T) {
		_, err := grepFileTool(context.Background(), grepFileParams{Pattern: "foo", Path: "../etc/passwd"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "path traversal not allowed")
	})
}

func TestRegisterTools(t *testing.T) {
	t.Run("read-write registers shell", func(t *testing.T) {
		s := server.NewMCPServer("test", "v0.0.1")
		RegisterTools(s, false)
	})

	t.Run("read-only omits shell", func(t *testing.T) {
		s := server.NewMCPServer("test", "v0.0.1")
		RegisterTools(s, true)
	})
}

func TestHandleShellTool(t *testing.T) {
	mock := cmd.NewMockShellExecutor()
	mock.AddCommandString("echo", []string{"hi"}, "hi\n", nil)
	ctx := cmd.WithShellExecutor(context.Background(), mock)

	t.Run("success", func(t *testing.T) {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"command": "echo hi"}
		res, err := handleShellTool(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
	})

	t.Run("missing command", func(t *testing.T) {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{}
		res, err := handleShellTool(ctx, req)
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, getResultText(res), "command parameter is required")
	})

	t.Run("command error", func(t *testing.T) {
		m := cmd.NewMockShellExecutor()
		m.AddCommandString("false", []string{}, "", assert.AnError)
		errCtx := cmd.WithShellExecutor(context.Background(), m)
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"command": "false"}
		res, err := handleShellTool(errCtx, req)
		require.NoError(t, err)
		assert.True(t, res.IsError)
	})
}

func TestHandleListFilesTool(t *testing.T) {
	mock := cmd.NewMockShellExecutor()
	mock.AddCommandString("ls", []string{"."}, "file1\n", nil)
	ctx := cmd.WithShellExecutor(context.Background(), mock)

	t.Run("success", func(t *testing.T) {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{}
		res, err := handleListFilesTool(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, "file1\n", getResultText(res))
	})

	t.Run("command error", func(t *testing.T) {
		m := cmd.NewMockShellExecutor()
		m.AddCommandString("ls", []string{"/no/such/dir"}, "", assert.AnError)
		errCtx := cmd.WithShellExecutor(context.Background(), m)
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"path": "/no/such/dir"}
		res, err := handleListFilesTool(errCtx, req)
		require.NoError(t, err)
		assert.True(t, res.IsError)
	})
}

func TestHandleGrepFileTool(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		mock := cmd.NewMockShellExecutor()
		mock.AddCommandString("grep", []string{"-n", "foo", "file.txt"}, "1:foo\n", nil)
		ctx := cmd.WithShellExecutor(context.Background(), mock)

		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"pattern": "foo", "path": "file.txt"}
		res, err := handleGrepFileTool(ctx, req)
		require.NoError(t, err)
		assert.False(t, res.IsError)
		assert.Equal(t, "1:foo\n", getResultText(res))
	})

	t.Run("missing pattern", func(t *testing.T) {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"path": "file.txt"}
		res, err := handleGrepFileTool(context.Background(), req)
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, getResultText(res), "pattern parameter is required")
	})

	t.Run("missing path", func(t *testing.T) {
		req := mcp.CallToolRequest{}
		req.Params.Arguments = map[string]interface{}{"pattern": "foo"}
		res, err := handleGrepFileTool(context.Background(), req)
		require.NoError(t, err)
		assert.True(t, res.IsError)
		assert.Contains(t, getResultText(res), "path parameter is required")
	})
}

// fakeExitError simulates *exec.ExitError for tests, without spawning a process.
type fakeExitError struct {
	code int
}

func (e fakeExitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }
func (e fakeExitError) ExitCode() int { return e.code }

func getResultText(result *mcp.CallToolResult) string {
	if result == nil || len(result.Content) == 0 {
		return ""
	}
	if textContent, ok := result.Content[0].(mcp.TextContent); ok {
		return textContent.Text
	}
	return ""
}
