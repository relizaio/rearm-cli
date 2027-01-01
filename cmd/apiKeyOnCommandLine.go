package cmd

import "github.com/spf13/cobra"

// apiKeyOnCommandLineRefusal is the refusal of a command that takes the API key secret only from the environment
// or a config file (CPROP-10 D14, CPROP-50); each command prints it after its own prefix.
const apiKeyOnCommandLineRefusal = "give the API key secret in the environment variable REARM_APIKEY (or REARM_API_KEY), not with --apikey: a command line shows in process lists and CI logs; nothing was sent"

// preRunRecordingAPIKey answers a PersistentPreRun that records in *onCommandLine whether --apikey (or -k) was on
// the command line, then loads the configuration. It replaces the root's hook (cobra runs only the nearest) and
// reads Changed before initConfig's bindFlags marks the flag set from the environment or a config file.
func preRunRecordingAPIKey(onCommandLine *bool) func(*cobra.Command, []string) {
	return func(cmd *cobra.Command, _ []string) {
		*onCommandLine = cmd.Flags().Changed("apikey")
		initConfig(cmd)
	}
}
