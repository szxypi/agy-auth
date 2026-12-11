//go:build windows

package cli

func runAgyProcess(a *App, binary string, args []string, env []string) (int, error) {
	return runAgySubprocess(a, binary, args, env)
}
