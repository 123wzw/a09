package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"time"

	"k8ssync/pkg/logger"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"go.uber.org/zap"
)

const (
	ManagedByAnnotation = "k8ssync.io/managed-by"
	ManagedByValue      = "k8ssync"
)

type ConfigMapSync struct {
	SourceClientset *kubernetes.Clientset
	TargetClientset *kubernetes.Clientset
}

func (c *ConfigMapSync) GetConfigMapsByLabel(namespace, labelSelector string) ([]corev1.ConfigMap, error) {
	configMaps, err := c.SourceClientset.CoreV1().ConfigMaps(namespace).List(
		context.TODO(),
		metav1.ListOptions{
			LabelSelector: labelSelector,
		},
	)
	if err != nil {
		return nil, err
	}

	return configMaps.Items, nil
}

func SerializeConfigMaps(configMaps []corev1.ConfigMap) ([]byte, error) {
	type ConfigMapData struct {
		Name            string            `json:"name"`
		Namespace       string            `json:"namespace"`
		Labels          map[string]string `json:"labels,omitempty"`
		Annotations     map[string]string `json:"annotations,omitempty"`
		Data            map[string]string `json:"data,omitempty"`
		BinaryData      map[string][]byte `json:"binaryData,omitempty"`
		ResourceVersion string            `json:"resourceVersion"`
	}

	var data []ConfigMapData
	for _, cm := range configMaps {
		data = append(data, ConfigMapData{
			Name:            cm.Name,
			Namespace:       cm.Namespace,
			Labels:          cm.Labels,
			Annotations:     cm.Annotations,
			Data:            cm.Data,
			BinaryData:      cm.BinaryData,
			ResourceVersion: cm.ResourceVersion,
		})
	}

	return json.MarshalIndent(data, "", "  ")
}

func DeserializeConfigMaps(data []byte) ([]corev1.ConfigMap, error) {
	type ConfigMapData struct {
		Name            string            `json:"name"`
		Namespace       string            `json:"namespace"`
		Labels          map[string]string `json:"labels,omitempty"`
		Annotations     map[string]string `json:"annotations,omitempty"`
		Data            map[string]string `json:"data,omitempty"`
		BinaryData      map[string][]byte `json:"binaryData,omitempty"`
		ResourceVersion string            `json:"resourceVersion"`
	}

	var cmData []ConfigMapData
	err := json.Unmarshal(data, &cmData)
	if err != nil {
		return nil, err
	}

	var configMaps []corev1.ConfigMap
	for _, d := range cmData {
		configMaps = append(configMaps, corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:            d.Name,
				Namespace:       d.Namespace,
				Labels:          d.Labels,
				Annotations:     d.Annotations,
				ResourceVersion: d.ResourceVersion,
			},
			Data:       d.Data,
			BinaryData: d.BinaryData,
		})
	}

	return configMaps, nil
}

func WriteToTempFile(data []byte) (string, error) {
	tmpFile, err := os.CreateTemp("", "k8ssync-configmaps-*.json")
	if err != nil {
		return "", err
	}
	defer tmpFile.Close()

	_, err = tmpFile.Write(data)
	if err != nil {
		return "", err
	}

	return tmpFile.Name(), nil
}

func ReadFromFile(filePath string) ([]byte, error) {
	return os.ReadFile(filePath)
}

func isManagedByK8ssync(cm *corev1.ConfigMap) bool {
	if cm.Annotations == nil {
		return false
	}
	return cm.Annotations[ManagedByAnnotation] == ManagedByValue
}

func addManagedAnnotation(cm *corev1.ConfigMap) {
	if cm.Annotations == nil {
		cm.Annotations = make(map[string]string)
	}
	cm.Annotations[ManagedByAnnotation] = ManagedByValue
}

func configMapsEqual(a, b *corev1.ConfigMap) bool {
	if !reflect.DeepEqual(a.Data, b.Data) {
		return false
	}
	if !reflect.DeepEqual(a.BinaryData, b.BinaryData) {
		return false
	}
	if !reflect.DeepEqual(a.Labels, b.Labels) {
		return false
	}
	return true
}

func (c *ConfigMapSync) ApplyConfigMap(configMap corev1.ConfigMap, force bool) error {
	logger.Info("Applying ConfigMap",
		zap.String("name", configMap.Name),
		zap.String("namespace", configMap.Namespace),
		zap.String("sourceResourceVersion", configMap.ResourceVersion),
		zap.Bool("force", force),
	)

	existingCM, err := c.TargetClientset.CoreV1().ConfigMaps(configMap.Namespace).Get(
		context.TODO(),
		configMap.Name,
		metav1.GetOptions{},
	)

	if err != nil {
		addManagedAnnotation(&configMap)
		_, err = c.TargetClientset.CoreV1().ConfigMaps(configMap.Namespace).Create(
			context.TODO(),
			&configMap,
			metav1.CreateOptions{},
		)
		if err != nil {
			return fmt.Errorf("failed to create ConfigMap: %v", err)
		}
		logger.Info("Created ConfigMap successfully",
			zap.String("name", configMap.Name),
			zap.String("namespace", configMap.Namespace),
		)
		return nil
	}

	isManaged := isManagedByK8ssync(existingCM)
	if !isManaged && !force {
		errMsg := "ConfigMap exists but is not managed by k8ssync, use --force to overwrite"
		logger.Warn(errMsg,
			zap.String("name", configMap.Name),
			zap.String("namespace", configMap.Namespace),
		)
		return errors.New(errMsg)
	}

	if configMapsEqual(existingCM, &configMap) {
		logger.Info("ConfigMap is already up to date, skipping update",
			zap.String("name", configMap.Name),
			zap.String("namespace", configMap.Namespace),
		)
		return nil
	}

	addManagedAnnotation(&configMap)
	patchData := map[string]interface{}{
		"metadata": map[string]interface{}{
			"labels":      configMap.Labels,
			"annotations": configMap.Annotations,
		},
		"data":       configMap.Data,
		"binaryData": configMap.BinaryData,
	}

	patchBytes, err := json.Marshal(patchData)
	if err != nil {
		return fmt.Errorf("failed to marshal patch: %v", err)
	}

	_, err = c.TargetClientset.CoreV1().ConfigMaps(configMap.Namespace).Patch(
		context.TODO(),
		configMap.Name,
		types.StrategicMergePatchType,
		patchBytes,
		metav1.PatchOptions{},
	)
	if err != nil {
		return fmt.Errorf("failed to patch ConfigMap: %v", err)
	}

	logger.Info("Updated ConfigMap successfully",
		zap.String("name", configMap.Name),
		zap.String("namespace", configMap.Namespace),
		zap.String("oldResourceVersion", existingCM.ResourceVersion),
		zap.Bool("wasManaged", isManaged),
	)

	return nil
}

type WatchConfig struct {
	Namespace     string
	LabelSelector string
	Force         bool
	SyncInterval  time.Duration
}

func (c *ConfigMapSync) WatchAndSync(ctx context.Context, cfg WatchConfig) error {
	logger.Info("Starting watch mode",
		zap.String("namespace", cfg.Namespace),
		zap.String("labelSelector", cfg.LabelSelector),
		zap.Bool("force", cfg.Force),
	)

	watchlist := &cache.ListWatch{
		ListFunc: func(options metav1.ListOptions) (interface{}, error) {
			options.LabelSelector = cfg.LabelSelector
			return c.SourceClientset.CoreV1().ConfigMaps(cfg.Namespace).List(ctx, options)
		},
		WatchFunc: func(options metav1.ListOptions) (watch.Interface, error) {
			options.LabelSelector = cfg.LabelSelector
			return c.SourceClientset.CoreV1().ConfigMaps(cfg.Namespace).Watch(ctx, options)
		},
	}

	handler := cache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			cm := obj.(*corev1.ConfigMap)
			detectedTime := time.Now()
			creationTime := cm.CreationTimestamp.Time
			latency := detectedTime.Sub(creationTime)

			logger.Info("ConfigMap added detected",
				zap.String("name", cm.Name),
				zap.String("namespace", cm.Namespace),
				zap.String("resourceVersion", cm.ResourceVersion),
				zap.Duration("eventLatency", latency),
			)

			startSync := time.Now()
			err := c.ApplyConfigMap(*cm, cfg.Force)
			syncDuration := time.Since(startSync)

			if err != nil {
				logger.Error("Failed to sync added ConfigMap",
					zap.String("name", cm.Name),
					zap.String("namespace", cm.Namespace),
					zap.Error(err),
				)
			} else {
				logger.Info("ConfigMap synced successfully",
					zap.String("name", cm.Name),
					zap.String("namespace", cm.Namespace),
					zap.Duration("syncDuration", syncDuration),
					zap.Duration("totalLatency", latency+syncDuration),
				)
			}
		},
		UpdateFunc: func(oldObj, newObj interface{}) {
			oldCM := oldObj.(*corev1.ConfigMap)
			newCM := newObj.(*corev1.ConfigMap)

			if oldCM.ResourceVersion == newCM.ResourceVersion {
				return
			}

			detectedTime := time.Now()
			var latency time.Duration
			if !newCM.ManagedFields.IsZero() && len(newCM.ManagedFields) > 0 {
				lastModified := newCM.ManagedFields[0].Time
				if lastModified != nil {
					latency = detectedTime.Sub(lastModified.Time)
				}
			}

			logger.Info("ConfigMap update detected",
				zap.String("name", newCM.Name),
				zap.String("namespace", newCM.Namespace),
				zap.String("oldResourceVersion", oldCM.ResourceVersion),
				zap.String("newResourceVersion", newCM.ResourceVersion),
				zap.Duration("eventLatency", latency),
			)

			startSync := time.Now()
			err := c.ApplyConfigMap(*newCM, cfg.Force)
			syncDuration := time.Since(startSync)

			if err != nil {
				logger.Error("Failed to sync updated ConfigMap",
					zap.String("name", newCM.Name),
					zap.String("namespace", newCM.Namespace),
					zap.Error(err),
				)
			} else {
				logger.Info("ConfigMap synced successfully",
					zap.String("name", newCM.Name),
					zap.String("namespace", newCM.Namespace),
					zap.Duration("syncDuration", syncDuration),
					zap.Duration("totalLatency", latency+syncDuration),
				)
			}
		},
		DeleteFunc: func(obj interface{}) {
			cm := obj.(*corev1.ConfigMap)
			logger.Info("ConfigMap deletion detected (not synced)",
				zap.String("name", cm.Name),
				zap.String("namespace", cm.Namespace),
				zap.String("resourceVersion", cm.ResourceVersion),
			)
		},
	}

	_, controller := cache.NewInformer(
		watchlist,
		&corev1.ConfigMap{},
		cfg.SyncInterval,
		handler,
	)

	logger.Info("Watch controller started")
	controller.Run(ctx.Done())
	logger.Info("Watch controller stopped")

	return nil
}
