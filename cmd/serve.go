package cmd

import (
	"context"
	"os"
	"time"

	"github.com/spf13/cobra"
	"go.opentelemetry.io/contrib/exporters/autoexport"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"

	"github.com/orianna-ai/build-cache/cache"
)

var serverConfig = cache.Config{
	BazelAddress:    bazelAddress,
	GoDir:           goDir,
	GoSocket:        goSocket,
	HTTPAddress:     httpAddress,
	LLVMSocket:      llvmSocket,
	LLVMTempDir:     llvmTempDir,
	RegistryAddress: registryAddress,
}

var meterProvider *sdkmetric.MeterProvider

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Serve a store to build tools",
	Long:  "Serve a store to build tools, each in the protocol it speaks: an http cache on 127.0.0.1:12321, a bazel cache on 127.0.0.1:12322, a registry cache on 127.0.0.1:12323, a go cache on ~/.build-cache/go.sock, and an llvm cache on ~/.build-cache/llvm.sock. Choose a store with a subcommand, and configure it with that subcommand's flags. Metrics are exported as configured by the standard OTEL_* environment variables, such as OTEL_METRICS_EXPORTER=otlp, and aren't exported by default.",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if os.Getenv("OTEL_METRICS_EXPORTER") == "" {
			return nil
		}

		reader, err := autoexport.NewMetricReader(cmd.Context())
		if err != nil {
			return err
		}

		res, err := resource.New(
			cmd.Context(),
			resource.WithAttributes(
				semconv.ServiceName("build-cache"),
				semconv.ServiceVersion(version),
			),
			resource.WithFromEnv(),
			resource.WithHost(),
		)
		if err != nil {
			return err
		}

		meterProvider = sdkmetric.NewMeterProvider(
			sdkmetric.WithReader(reader),
			sdkmetric.WithResource(res),
		)

		otel.SetMeterProvider(meterProvider)

		return nil
	},
	PersistentPostRunE: func(cmd *cobra.Command, args []string) error {
		if meterProvider == nil {
			return nil
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		return meterProvider.Shutdown(ctx)
	},
}

func init() {
	rootCmd.AddCommand(serveCmd)
}
