# k8ssync - Kubernetes ConfigMap Sync Tool

k8ssync 是一个使用 Go 和 Cobra 库编写的 CLI 工具，用于在 Kubernetes 集群之间同步 ConfigMap。

## 功能特性

- 从源 Kubernetes 集群读取指定 Label 的 ConfigMap
- 序列化 ConfigMap 数据
- 通过标准输出或临时文件传递序列化内容
- 将 ConfigMap 应用到目标 Kubernetes 集群（支持不同的 kubeconfig）
- 使用 Zap 日志库输出结构化 JSON 日志，记录资源版本 (ResourceVersion)

## 安装

```bash
go mod download
go build -o k8ssync
```

## 使用方法

### 基本命令

```bash
# 查看帮助
./k8ssync --help

# 查看 sync 命令帮助
./k8ssync sync --help
```

### 常用选项

- `-s, --source-kubeconfig`: 源集群 kubeconfig 文件路径（默认: ~/.kube/config）
- `-t, --target-kubeconfig`: 目标集群 kubeconfig 文件路径（默认: ~/.kube/config）
- `-l, --label`: 用于过滤 ConfigMap 的 Label 选择器（例如: app=myapp）
- `-n, --namespace`: 指定命名空间（默认: 所有命名空间）
- `-f, --temp-file`: 使用临时文件传输 ConfigMap 而不是标准输出
- `-o, --output`: 将序列化的 ConfigMap 写入指定文件
- `-i, --input`: 从文件读取 ConfigMap 而不是从源集群读取
- `--force`: 强制覆盖已存在的 ConfigMap，即使不是由 k8ssync 创建的
- `-w, --watch`: 启用 watch 模式，持续监听并同步 ConfigMap 变化
- `--sync-interval`: watch 模式下的重新同步间隔（例如：5m, 30s）

### 使用示例

1. **从源集群导出 ConfigMap 到标准输出**:
   ```bash
   ./k8ssync sync -l app=myapp -n default
   ```

2. **从源集群导出 ConfigMap 并保存到文件**:
   ```bash
   ./k8ssync sync -l app=myapp -n default -o configmaps.json
   ```

3. **使用临时文件传输并应用到目标集群**:
   ```bash
   ./k8ssync sync -l app=myapp -n default -f -t /path/to/target/kubeconfig
   ```

4. **从文件读取并应用到目标集群**:
   ```bash
   ./k8ssync sync -i configmaps.json -t /path/to/target/kubeconfig
   ```

5. **完整的跨集群同步**:
   ```bash
   ./k8ssync sync -s /path/to/source/kubeconfig -t /path/to/target/kubeconfig -l app=myapp -n default -o output.json
   ```

## 项目结构

```
k8ssync/
├── main.go                 # 程序入口
├── cmd/
│   ├── root.go            # 根命令
│   └── sync.go            # sync 子命令
└── pkg/
    ├── logger/
    │   └── logger.go      # Zap 日志初始化
    └── k8s/
        ├── client.go      # Kubernetes 客户端
        └── configmap.go   # ConfigMap 操作
```

## 安全机制

k8ssync 使用 Annotation 来标记由本工具创建的 ConfigMap：

- Annotation: `k8ssync.io/managed-by: k8ssync`

### 行为说明：

1. **新建 ConfigMap**：自动添加 managed-by annotation
2. **更新已存在的 k8ssync 管理的 ConfigMap**：正常更新
3. **更新非 k8ssync 管理的 ConfigMap**：默认拒绝，防止误覆盖
4. **使用 --force**：强制覆盖非 k8ssync 管理的 ConfigMap

## 日志输出示例

```json
{
  "timestamp": "2024-01-01T12:00:00Z",
  "level": "info",
  "caller": "k8s/configmap.go:152",
  "message": "Applying ConfigMap",
  "name": "my-config",
  "namespace": "default",
  "sourceResourceVersion": "12345",
  "force": false
}
```

### 警告日志示例（非管理的 ConfigMap）：

```json
{
  "timestamp": "2024-01-01T12:00:00Z",
  "level": "warn",
  "caller": "k8s/configmap.go:186",
  "message": "ConfigMap exists but is not managed by k8ssync, use --force to overwrite",
  "name": "existing-config",
  "namespace": "default"
}
```

### Watch 模式日志示例：

```json
{
  "timestamp": "2024-01-01T12:00:00Z",
  "level": "info",
  "caller": "k8s/configmap.go:248",
  "message": "Starting watch mode",
  "namespace": "default",
  "labelSelector": "app=myapp",
  "force": false
}
```

```json
{
  "timestamp": "2024-01-01T12:00:05Z",
  "level": "info",
  "caller": "k8s/configmap.go:314",
  "message": "ConfigMap update detected",
  "name": "my-config",
  "namespace": "default",
  "oldResourceVersion": "12345",
  "newResourceVersion": "12346",
  "eventLatency": "234ms"
}
```

```json
{
  "timestamp": "2024-01-01T12:00:05Z",
  "level": "info",
  "caller": "k8s/configmap.go:333",
  "message": "ConfigMap synced successfully",
  "name": "my-config",
  "namespace": "default",
  "syncDuration": "156ms",
  "totalLatency": "390ms"
}
```
