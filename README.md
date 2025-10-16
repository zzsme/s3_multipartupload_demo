# S3 分片上传及断点续传演示项目

![效果](./demo.png)  

## 项目概述

该项目提供了基于AWS S3兼容协议的大文件分片上传和断点续传功能演示，包含完整的前后端实现。它通过分片上传和断点续传技术，解决了大文件上传过程中因网络不稳定导致的上传失败问题，同时提高了上传效率。

## 系统架构

系统由前端HTML页面和后端Go服务组成：

1. **前端**：提供用户界面，处理文件分片、上传进度显示和断点续传逻辑
2. **后端**：提供S3操作的API接口，处理分片创建、预签名URL生成和分片合并请求

整体架构流程图：

```mermaid
#sequenceDiagram
    参与者 用户
    参与者 浏览器
    参与者 后端服务
    参与者 S3存储
    
    用户->>浏览器: 选择文件并点击上传
    浏览器->>浏览器: 计算文件MD5指纹(分片)
    浏览器->>后端服务: 1️⃣ 创建分片上传(createMultipart)
    后端服务->>S3存储: 创建Multipart Upload
    S3存储-->>后端服务: 返回uploadId
    后端服务-->>浏览器: 返回uploadId
    
    浏览器->>后端服务: 2️⃣ 获取分片上传预签名URL(presignParts)
    后端服务->>S3存储: 生成分片上传的预签名URL
    S3存储-->>后端服务: 返回签名URL列表
    后端服务-->>浏览器: 返回签名URL列表
    
    loop 并发上传分片
        浏览器->>S3存储: 使用预签名URL直接上传分片
        S3存储-->>浏览器: 返回ETag
        浏览器->>浏览器: 记录上传状态(用于断点续传)
    end
    
    浏览器->>后端服务: 3️⃣ 合并分片(completeUpload)
    后端服务->>S3存储: 请求合并所有分片
    S3存储-->>后端服务: 合并完成确认
    后端服务-->>浏览器: 返回上传成功消息
    浏览器->>用户: 显示上传完成
```

## 核心功能特性

1. **大文件分片上传**：将大文件分割成多个小片段，默认每片5MB
2. **并发上传**：支持多个分片同时上传，提高上传速度
3. **断点续传**：
   - 记录已上传分片状态，支持中断后续传
   - 使用LocalStorage存储上传任务进度
4. **上传进度显示**：实时显示上传进度和状态
5. **错误重试机制**：
   - 自动重试失败的分片上传
   - 可配置最大重试次数和延迟
6. **CORS支持**：后端配置跨域资源共享，支持前端直接访问S3
7. **MD5校验**：客户端预先计算分片MD5值，确保上传完整性

## 技术实现细节

### 后端实现 (main.go)

后端基于Go语言实现，提供三个主要API端点：

1. **创建分片上传**:
```go
// 创建分片上传任务
func (h *S3Handler) CreateMultipart(w http.ResponseWriter, r *http.Request) {
    // ... 
    resp, err := h.S3Client.CreateMultipartUpload(&s3.CreateMultipartUploadInput{
        Bucket: aws.String(h.Bucket),
        Key:    aws.String(req.Key),
    })
    // ...
}
```

2. **生成分片上传预签名URL**:
```go
// 为每个分片生成预签名URL
func (h *S3Handler) PresignParts(w http.ResponseWriter, r *http.Request) {
    // ...
    for i := 1; i <= partCount; i++ {
        uploadReq, _ := h.S3Client.UploadPartRequest(&s3.UploadPartInput{
            Bucket:     aws.String(h.Bucket),
            Key:        aws.String(key),
            UploadId:   aws.String(uploadId),
            PartNumber: aws.Int64(int64(i)),
        })
        urlStr, err := uploadReq.Presign(15 * time.Minute)
        // ...
    }
    // ...
}
```

3. **完成分片上传**:
```go
// 合并所有已上传分片
func (h *S3Handler) CompleteUpload(w http.ResponseWriter, r *http.Request) {
    // ...
    _, err = h.S3Client.CompleteMultipartUpload(&s3.CompleteMultipartUploadInput{
        Bucket:   aws.String(h.Bucket),
        Key:      aws.String(req.Key),
        UploadId: aws.String(req.UploadID),
        MultipartUpload: &s3.CompletedMultipartUpload{
            Parts: completedParts,
        },
    })
    // ...
}
```

### 前端实现 (index.html)

前端使用纯JavaScript实现，核心功能包括：

1. **文件分片处理**：
```javascript
// 文件分片大小设置
const CHUNK_SIZE = 5 * 1024 * 1024; // 每片 5MB
```

2. **MD5计算**：
```javascript
// 计算文件分片的 MD5 哈希值
async function calculateMD5(blob) {
    return new Promise((resolve) => {
        const reader = new FileReader();
        reader.onload = function(e) {
            const spark = new SparkMD5.ArrayBuffer();
            spark.append(e.target.result);
            const md5Hash = spark.end();
            resolve(`"${md5Hash}"`);
        };
        reader.readAsArrayBuffer(blob);
    });
}
```

3. **断点续传实现**：
```javascript
// 保存和加载上传任务状态
function saveTaskState(key, state) {
    const all = JSON.parse(localStorage.getItem(STORAGE_KEY) || "{}");
    all[key] = state;
    localStorage.setItem(STORAGE_KEY, JSON.stringify(all));
}

function loadTaskState(key) {
    const all = JSON.parse(localStorage.getItem(STORAGE_KEY) || "{}");
    return all[key];
}
```

4. **并发上传控制**：
```javascript
// 并发上传控制
const CONCURRENCY = 3;
// ...
const pool = [];
for (const i of needUpload) {
    const p = uploadPart(i);
    pool.push(p);
    if (pool.length >= CONCURRENCY) {
        await Promise.race(pool.map(t => t.catch(() => null)));
        pool.splice(0, pool.length - CONCURRENCY + 1);
    }
}
await Promise.all(pool);
```

5. **错误重试机制**：
```javascript
// 上传重试配置
const MAX_RETRIES = 3; // 最大重试次数
const RETRY_DELAY = 1000; // 重试间隔时间(毫秒)
// ...
async function attemptUpload(retryCount = 0) {
    try {
        // 上传逻辑...
    } catch (error) {
        // 达到最大重试次数
        if (retryCount >= MAX_RETRIES) {
            throw new Error(`分片 ${i} 上传失败，已重试 ${retryCount} 次: ${error.message}`);
        }
        
        // 延迟后重试
        await delay(RETRY_DELAY);
        return attemptUpload(nextRetry);
    }
}
```

## S3 API核心实现

项目的底层S3操作基于`aws-sdk-go`实现，主要包括：

1. **客户端初始化**：
```go
// 初始化 S3 客户端
func NewS3Handler(bucket, region, endpoint, accessKey, secretKey string) (*S3Handler, error) {
    creds := credentials.NewStaticCredentials(accessKey, secretKey, "")
    config := aws.NewConfig().
        WithRegion(region).
        WithEndpoint(endpoint).
        WithCredentials(creds).
        WithS3ForcePathStyle(true)
    // ...
}
```

2. **分片上传API调用**：封装了AWS S3的CreateMultipartUpload、UploadPart和CompleteMultipartUpload操作。

## 使用方法

### 启动服务

1. 修改`main.go`中的S3配置参数：
```go
bucket := "your-bucket"
region := "your-region"
endpoint := "http://your-s3-endpoint"
accessKey := "your-access-key"
secretKey := "your-secret-key"
```

2. 启动后端服务：
```bash
go run main.go
```

3. 服务将在本地8080端口运行，提供API接口

### 使用前端页面

1. 打开`index.html`文件
2. 选择要上传的文件
3. 点击"开始上传"按钮开始新上传
4. 如果上传中断，可以点击"恢复上传"按钮继续上传

### 上传流程

1. 选择文件后，系统会计算文件分片的MD5值
2. 创建分片上传任务，获取uploadId
3. 获取所有分片的预签名URL
4. 并发上传分片到S3存储
5. 所有分片上传完成后，合并分片完成上传

## 注意事项

1. 默认分片大小为5MB，可根据需要在前端代码中调整
2. 上传并发数默认为3，可在前端代码中修改
3. 断点续传信息存储在浏览器的LocalStorage中，清除浏览器缓存会丢失续传信息
4. 上传任务状态会在完成后自动清除
5. 服务端需要正确配置CORS，允许前端直接访问S3服务

## 技术亮点

1. **无服务器中转**：前端直接通过预签名URL上传到S3，减轻服务器负担
2. **并发上传控制**：通过Promise实现的并发控制，避免过多并发导致的资源占用
3. **分阶段进度显示**：MD5计算、分片上传、合并分别配比进度百分比
4. **健壮的错误处理**：包括网络错误、超时处理和自动重试机制
5. **ETag处理**：正确处理S3返回的带引号ETag，确保合并请求格式正确

## 扩展优化方向

1. 增加文件类型限制和大小校验
2. 添加上传前文件压缩功能
3. 实现文件秒传（通过文件指纹判断是否已存在）
4. 增加更详细的上传状态和错误日志记录
5. 优化移动端体验和响应式设计
