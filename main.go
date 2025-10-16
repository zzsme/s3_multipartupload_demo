package main

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/s3"
)

type S3Handler struct {
	S3Client *s3.S3
	Bucket   string
	Region   string
}

// 初始化 S3 客户端
func NewS3Handler(bucket, region, endpoint, accessKey, secretKey string) (*S3Handler, error) {
	creds := credentials.NewStaticCredentials(accessKey, secretKey, "")
	config := aws.NewConfig().
		WithRegion(region).
		WithEndpoint(endpoint).
		WithCredentials(creds).
		WithS3ForcePathStyle(true)

	sess, err := session.NewSession(config)
	if err != nil {
		return nil, err
	}
	return &S3Handler{
		S3Client: s3.New(sess),
		Bucket:   bucket,
		Region:   region,
	}, nil
}

// ----------- 请求结构体 -----------
type CreateMultipartRequest struct {
	Key string `json:"key"`
}

type CompleteUploadRequest struct {
	Key      string `json:"key"`
	UploadID string `json:"uploadId"`
	Parts    []struct {
		ETag       string `json:"ETag"`
		PartNumber int64  `json:"PartNumber"`
	} `json:"parts"`
}

// JSON 响应辅助函数
func jsonResponse(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

// 错误响应辅助函数 - 确保返回的是JSON格式
func jsonError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{
		"error": message,
	})
}

// CORS 中间件
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS, PUT, DELETE")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, Authorization")
		// 关键修复：暴露 ETag 头给前端，让前端可以访问到这个头
		w.Header().Set("Access-Control-Expose-Headers", "ETag, etag")

		if r.Method == "OPTIONS" {
			w.WriteHeader(204)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// 1️⃣ 创建分片上传
func (h *S3Handler) CreateMultipart(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	body, err := ioutil.ReadAll(r.Body)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "Error reading request body")
		return
	}

	var req CreateMultipartRequest
	if err := json.Unmarshal(body, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "Error parsing JSON")
		return
	}

	if req.Key == "" {
		jsonError(w, http.StatusBadRequest, "Key is required")
		return
	}

	resp, err := h.S3Client.CreateMultipartUpload(&s3.CreateMultipartUploadInput{
		Bucket: aws.String(h.Bucket),
		Key:    aws.String(req.Key),
	})
	if err != nil {
		jsonError(w, http.StatusInternalServerError, fmt.Sprintf("Error creating multipart upload: %v", err))
		return
	}

	jsonResponse(w, http.StatusOK, map[string]string{
		"uploadId": *resp.UploadId,
	})
}

// 2️⃣ 生成预签名 URL（每个分片）
func (h *S3Handler) PresignParts(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	query := r.URL.Query()
	key := query.Get("key")
	uploadId := query.Get("uploadId")
	partCountStr := query.Get("partCount")

	if key == "" || uploadId == "" || partCountStr == "" {
		jsonError(w, http.StatusBadRequest, "key, uploadId and partCount are required")
		return
	}

	partCount, err := strconv.Atoi(partCountStr)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "partCount must be a valid number")
		return
	}

	urls := make([]string, partCount)

	for i := 1; i <= partCount; i++ {
		// 创建 UploadPartRequest 对象
		uploadReq, _ := h.S3Client.UploadPartRequest(&s3.UploadPartInput{
			Bucket:     aws.String(h.Bucket),
			Key:        aws.String(key),
			UploadId:   aws.String(uploadId),
			PartNumber: aws.Int64(int64(i)),
		})

		// 生成预签名URL
		urlStr, err := uploadReq.Presign(15 * time.Minute)
		if err != nil {
			jsonError(w, http.StatusInternalServerError, fmt.Sprintf("Error presigning part %d: %v", i, err))
			return
		}
		urls[i-1] = urlStr
	}

	jsonResponse(w, http.StatusOK, map[string][]string{
		"urls": urls,
	})
}

// 3️⃣ 完成上传
func (h *S3Handler) CompleteUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	body, err := ioutil.ReadAll(r.Body)
	if err != nil {
		jsonError(w, http.StatusBadRequest, "Error reading request body")
		return
	}

	var req CompleteUploadRequest
	if err := json.Unmarshal(body, &req); err != nil {
		jsonError(w, http.StatusBadRequest, "Error parsing JSON")
		return
	}

	if req.Key == "" || req.UploadID == "" || len(req.Parts) == 0 {
		jsonError(w, http.StatusBadRequest, "Key, uploadId and parts are required")
		return
	}

	completedParts := make([]*s3.CompletedPart, 0, len(req.Parts))
	for _, p := range req.Parts {
		// 跳过无效的 ETag
		if p.ETag == "" {
			jsonError(w, http.StatusBadRequest, fmt.Sprintf("Part %d has empty ETag", p.PartNumber))
			return
		}

		// 去除 ETag 中的引号
		etag := p.ETag
		if len(etag) > 2 && etag[0] == '"' && etag[len(etag)-1] == '"' {
			etag = etag[1 : len(etag)-1]
		}

		completedParts = append(completedParts, &s3.CompletedPart{
			ETag:       aws.String(etag),
			PartNumber: aws.Int64(p.PartNumber),
		})
	}

	_, err = h.S3Client.CompleteMultipartUpload(&s3.CompleteMultipartUploadInput{
		Bucket:   aws.String(h.Bucket),
		Key:      aws.String(req.Key),
		UploadId: aws.String(req.UploadID),
		MultipartUpload: &s3.CompletedMultipartUpload{
			Parts: completedParts,
		},
	})
	if err != nil {
		jsonError(w, http.StatusInternalServerError, fmt.Sprintf("Error completing multipart upload: %v", err))
		return
	}

	jsonResponse(w, http.StatusOK, map[string]string{
		"message": "upload completed",
	})
}

// ----------- 启动服务 -----------
func main() {
	// S3 配置 - 使用环境变量或配置文件获取这些值更安全
	bucket := "your-bucket"               // 替换为实际的存储桶名称
	region := "your-region"               // 替换为实际的区域
	endpoint := "http://your-s3-endpoint" // 可替换为自定义S3兼容服务的地址，如 MinIO
	accessKey := "your-access-key"        // 替换为实际的访问密钥
	secretKey := "your-secret-key"        // 替换为实际的访问密钥

	handler, err := NewS3Handler(bucket, region, endpoint, accessKey, secretKey)
	if err != nil {
		panic(err)
	}

	// 创建路由器
	mux := http.NewServeMux()

	// 注册处理函数
	mux.HandleFunc("/createMultipart", handler.CreateMultipart)
	mux.HandleFunc("/presignParts", handler.PresignParts)
	mux.HandleFunc("/completeUpload", handler.CompleteUpload)

	// 包装路由器使其支持CORS
	corsHandler := corsMiddleware(mux)

	fmt.Println("🚀 Server started on :8080")
	if err := http.ListenAndServe(":8080", corsHandler); err != nil {
		panic(err)
	}
}
