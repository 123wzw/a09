package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8ssync/pkg/k8s"
	"k8ssync/pkg/logger"

	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

var (
	sourceKubeconfig string
	targetKubeconfig string
	labelSelector    string
	namespace        string
	useTempFile      bool
	outputFile       string
	inputFile        string
	force            bool
	watchMode        bool
	syncInterval     time.Duration
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync ConfigMaps from source cluster to target cluster",
	Long:  `Sync ConfigMaps from a source Kubernetes cluster to a target Kubernetes cluster based on label selectors.`,
	Run:   runSync,
}

func init() {
	rootCmd.AddCommand(syncCmd)

	syncCmd.Flags().StringVarP(&sourceKubeconfig, "source-kubeconfig", "s", "", "Path to source kubeconfig file (default: ~/.kube/config)")
	syncCmd.Flags().StringVarP(&targetKubeconfig, "target-kubeconfig", "t", "", "Path to target kubeconfig file (default: ~/.kube/config)")
	syncCmd.Flags().StringVarP(&labelSelector, "label", "l", "", "Label selector to filter ConfigMaps (e.g., app=myapp)")
	syncCmd.Flags().StringVarP(&namespace, "namespace", "n", "", "Namespace to search for ConfigMaps (default: all namespaces)")
	syncCmd.Flags().BoolVarP(&useTempFile, "temp-file", "f", false, "Use a temporary file to transfer ConfigMaps instead of stdout")
	syncCmd.Flags().StringVarP(&outputFile, "output", "o", "", "Write serialized ConfigMaps to a specific file")
	syncCmd.Flags().StringVarP(&inputFile, "input", "i", "", "Read ConfigMaps from a file instead of source cluster")
	syncCmd.Flags().BoolVar(&force, "force", false, "Force overwrite existing ConfigMaps even if not managed by k8ssync")
	syncCmd.Flags().BoolVarP(&watchMode, "watch", "w", false, "Enable watch mode, continuously sync ConfigMap changes")
	syncCmd.Flags().DurationVar(&syncInterval, "sync-interval", 10*time.Minute, "Resync interval for watch mode (e.g., 5m, 30s)")
}

func runSync(cmd *cobra.Command, args []string) {
	if watchMode {
		runWatchMode()
		return
	}

	var configMapsData []byte
	var err error

	if inputFile != "" {
		logger.Info("Reading ConfigMaps from file", zap.String("file", inputFile))
		configMapsData, err = k8s.ReadFromFile(inputFile)
		if err != nil {
			logger.Fatal("Failed to read from file", zap.Error(err))
		}
	} else {
		if labelSelector == "" {
			logger.Fatal("Label selector is required when reading from source cluster")
		}

		logger.Info("Connecting to source cluster")
		sourceClient, err := k8s.GetClientset(sourceKubeconfig)
		if err != nil {
			logger.Fatal("Failed to create source client", zap.Error(err))
		}

		cmSync := &k8s.ConfigMapSync{
			SourceClientset: sourceClient,
		}

		logger.Info("Fetching ConfigMaps from source cluster",
			zap.String("namespace", namespace),
			zap.String("labelSelector", labelSelector),
		)

		ns := namespace
		if ns == "" {
			ns = ""
		}

		configMaps, err := cmSync.GetConfigMapsByLabel(ns, labelSelector)
		if err != nil {
			logger.Fatal("Failed to get ConfigMaps from source", zap.Error(err))
		}

		if len(configMaps) == 0 {
			logger.Info("No ConfigMaps found matching the criteria")
			return
		}

		logger.Info("Found ConfigMaps", zap.Int("count", len(configMaps)))
		for _, cm := range configMaps {
			logger.Info("ConfigMap found",
				zap.String("name", cm.Name),
				zap.String("namespace", cm.Namespace),
				zap.String("resourceVersion", cm.ResourceVersion),
			)
		}

		configMapsData, err = k8s.SerializeConfigMaps(configMaps)
		if err != nil {
			logger.Fatal("Failed to serialize ConfigMaps", zap.Error(err))
		}

		if useTempFile {
			tmpFile, err := k8s.WriteToTempFile(configMapsData)
			if err != nil {
				logger.Fatal("Failed to write to temp file", zap.Error(err))
			}
			logger.Info("ConfigMaps written to temp file", zap.String("file", tmpFile))
			fmt.Println(tmpFile)
		} else if outputFile != "" {
			err = os.WriteFile(outputFile, configMapsData, 0644)
			if err != nil {
				logger.Fatal("Failed to write to output file", zap.Error(err))
			}
			logger.Info("ConfigMaps written to output file", zap.String("file", outputFile))
		} else {
			fmt.Println(string(configMapsData))
		}
	}

	if inputFile != "" || useTempFile || outputFile != "" {
		if targetKubeconfig != "" || inputFile != "" {
			logger.Info("Connecting to target cluster")
			targetClient, err := k8s.GetClientset(targetKubeconfig)
			if err != nil {
				logger.Fatal("Failed to create target client", zap.Error(err))
			}

			cmSync := &k8s.ConfigMapSync{
				TargetClientset: targetClient,
			}

			configMaps, err := k8s.DeserializeConfigMaps(configMapsData)
			if err != nil {
				logger.Fatal("Failed to deserialize ConfigMaps", zap.Error(err))
			}

			logger.Info("Applying ConfigMaps to target cluster", zap.Int("count", len(configMaps)))

			for _, cm := range configMaps {
				err = cmSync.ApplyConfigMap(cm, force)
				if err != nil {
					logger.Error("Failed to apply ConfigMap",
						zap.String("name", cm.Name),
						zap.String("namespace", cm.Namespace),
						zap.Error(err),
					)
				}
			}

			logger.Info("Sync completed successfully")
		}
	}
}

func runWatchMode() {
	if labelSelector == "" {
		logger.Fatal("Label selector is required for watch mode")
	}

	if targetKubeconfig == "" {
		logger.Fatal("Target kubeconfig is required for watch mode")
	}

	logger.Info("Connecting to source cluster")
	sourceClient, err := k8s.GetClientset(sourceKubeconfig)
	if err != nil {
		logger.Fatal("Failed to create source client", zap.Error(err))
	}

	logger.Info("Connecting to target cluster")
	targetClient, err := k8s.GetClientset(targetKubeconfig)
	if err != nil {
		logger.Fatal("Failed to create target client", zap.Error(err))
	}

	cmSync := &k8s.ConfigMapSync{
		SourceClientset: sourceClient,
		TargetClientset: targetClient,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		logger.Info("Received shutdown signal, stopping watch", zap.String("signal", sig.String()))
		cancel()
	}()

	watchCfg := k8s.WatchConfig{
		Namespace:     namespace,
		LabelSelector: labelSelector,
		Force:         force,
		SyncInterval:  syncInterval,
	}

	err = cmSync.WatchAndSync(ctx, watchCfg)
	if err != nil {
		logger.Fatal("Watch mode error", zap.Error(err))
	}
}
