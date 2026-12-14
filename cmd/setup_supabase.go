package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var setupSupabaseCmd = &cobra.Command{
	Use:   "supabase",
	Short: "Point the Supabase CLI's image pulls at the registry cache",
	Long:  "Point the Supabase CLI's image pulls at the registry cache, by exporting SUPABASE_INTERNAL_IMAGE_REGISTRY as the registry cache's mirror of public.ecr.aws, where the Supabase CLI pulls its images from. supabase start then pulls each image's layers from the cache, and from public.ecr.aws only the first time.",
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		script, err := setupSupabase(registryAddress)
		cobra.CheckErr(err)

		fmt.Fprint(cmd.OutOrStdout(), script)
	},
}

func init() {
	setupCmd.AddCommand(setupSupabaseCmd)
}

// setupSupabase returns the shell code that points the Supabase CLI at the registry cache.
func setupSupabase(registryAddress string) (string, error) {
	return fmt.Sprintf(`
[ -n "${SUPABASE_INTERNAL_IMAGE_REGISTRY:-}" ] || export SUPABASE_INTERNAL_IMAGE_REGISTRY='%s/public.ecr.aws'
`, registryAddress), nil
}
