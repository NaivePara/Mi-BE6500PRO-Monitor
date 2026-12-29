# 本分支说明

本分支基于 [MisakaXeon/Mi-BE6500PRO-Monitor](https://github.com/MisakaXeon/Mi-BE6500PRO-Monitor)
**v1.1.0** 修改，原作者为 **MisakaXeon**，遵循 MIT 许可证。

## 新增内容

- 四个 2.5G 网口的链路状态、协商速率、实时收发速率（`ssdk_sh mib counter`）。
- `wifi0` / `wifi1` 两路 WiFi 射频温度（`thermaltool -i wifiX -get`）。
- 面板新增「网口速率」区块：每口链速、实时上下行、总吞吐历史曲线。
- WiFi 温度并入温度分区图、峰值温度和顶部摘要。
- 最低 Go 版本调整为 1.22，便于在常见发行版上直接构建。

所有新增采集均为只读命令，不修改网卡协商、驱动或系统配置。

## 发布到自己的 GitHub

1. 在 GitHub 上 Fork 原项目，或用本目录新建仓库；请保留 `LICENSE`、README 的作者署名和链接。
2. 把本目录的文件覆盖到仓库，提交并推送。
3. 仓库内的 GitHub Actions 会重新编译 `bin/router-monitor_linux_arm64` 并刷新 `checksums.txt`。
4. 若希望路由器在线更新指向自己的仓库，请把 `scripts/update.sh` 和 `scripts/install.sh`
   中的默认更新地址改成自己的 GitHub 仓库；不改也能继续从原项目更新（但会覆盖本分支改动）。

## 构建

```sh
go test ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build \
  -trimpath -ldflags="-s -w -X main.version=$(cat VERSION)" \
  -o bin/router-monitor_linux_arm64 .
sh scripts/generate_checksums.sh
```
