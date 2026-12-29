# Video Manager Backend

Go 后端服务，包含 API Gateway 与独立的 `video-worker` 转码服务。

## 架构

```text
Next.js → Go API → PostgreSQL
                  ↓
                Redis → Asynq → video-worker → FFmpeg → COS → CDN
```

## 服务

| 服务 | 说明 |
|------|------|
| `cmd/api` | HTTP API，处理上传、列表、播放授权 |
| `cmd/video-worker` | 独立转码 Worker，消费 Asynq 队列 |

## 快速开始

### 1. 启动依赖

```bash
docker compose up -d
```

### 2. 配置环境变量

```bash
cp backend/.env.example backend/.env
# 编辑 COS / CDN 配置
```

### 3. 安装依赖并运行

```bash
cd backend
go mod tidy

# API 服务
go run ./cmd/api

# 转码 Worker（另开终端）
go run ./cmd/video-worker
```

## API

| 方法 | 路径 | 认证 | 说明 |
|------|------|------|------|
| POST | `/api/admin/videos/upload` | 无 | 整文件上传，返回 `videoId` |
| POST | `/api/admin/videos/upload/init` | 无 | 初始化大文件分片上传 |
| GET | `/api/admin/videos/upload/{uploadId}` | 无 | 查询分片上传进度 |
| PUT | `/api/admin/videos/upload/{uploadId}/chunks/{index}` | 无 | 上传单个分片 |
| POST | `/api/admin/videos/upload/{uploadId}/complete` | 无 | 合并分片并触发转码 |
| GET | `/api/videos` | 无 | 视频列表 |
| GET | `/api/videos/{id}` | 无 | 视频详情 |
| GET | `/api/videos/{id}/play` | 需要 | 获取仅限当前视频的临时 HLS 地址 |
| POST | `/api/videos/{id}/segments` | 需要 | 上报切片观看（+6秒配额） |

### 认证

播放授权接受 Supabase 或腾讯登录令牌。播放器直接使用返回的 playUrl，请勿共享或持久化该地址。视频服务会在请求媒体分片时核对权限并记录观看用量，客户端无需重复上报同一分片。

```http
Authorization: Bearer <access_token>
```

### 播放授权响应

```json
{
  "playUrl": "https://api.example.com/api/videos/1001/media/index.m3u8?ticket=example",
  "expireAt": 1711111111
}
```

### 观看配额超限

```http
HTTP/1.1 403 Forbidden

{
  "code": "WATCH_LIMIT_EXCEEDED",
  "message": "Daily watch limit exceeded"
}
```

## 数据库

使用标准 PostgreSQL，初始化脚本位于 `backend/migrations/001_init.sql`。

## Redis 设计

- 观看时长：`video:usage:{date}:{userId}`，TTL 48h
- 在线设备：`video:online:{userId}`，TTL 60s

## 转码流程

1. 上传 MP4 → 创建 `waiting` 记录
2. 推送 `video:transcode` 任务到 Asynq
3. Worker：`ffprobe` 分析 → `ffmpeg -c copy` 生成 HLS fMP4 → 上传 COS → 更新为 `ready`
