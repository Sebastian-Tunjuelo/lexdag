package blobs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/google/uuid"
)

const defaultS3Region = "us-east-1"

// S3Store implementa BlobStore sobre cualquier servicio compatible con S3 (MinIO, Cloudflare R2).
type S3Store struct {
	client *s3.Client
	bucket string
}

// NewS3Store construye un cliente S3 v2 con endpoint personalizado, estilo de ruta configurable
// y cálculo de checksums bajo demanda para compatibilidad con MinIO y Cloudflare R2.
func NewS3Store(_ context.Context, cfg S3Config) (*S3Store, error) {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		return nil, errors.New("blobs: LEXDAG_S3_ENDPOINT es obligatoria")
	}
	parsedURL, err := url.Parse(endpoint)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, errors.New("blobs: LEXDAG_S3_ENDPOINT debe ser una URL http(s) válida con host")
	}

	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return nil, errors.New("blobs: LEXDAG_S3_BUCKET es obligatoria")
	}
	accessKey := strings.TrimSpace(cfg.AccessKeyID)
	if accessKey == "" {
		return nil, errors.New("blobs: LEXDAG_S3_ACCESS_KEY_ID es obligatoria")
	}
	secretKey := strings.TrimSpace(cfg.SecretAccessKey)
	if secretKey == "" {
		return nil, errors.New("blobs: LEXDAG_S3_SECRET_ACCESS_KEY es obligatoria")
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = defaultS3Region
	}

	creds := aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(accessKey, secretKey, ""))
	client := s3.New(s3.Options{
		Region:                       region,
		BaseEndpoint:                 aws.String(endpoint),
		UsePathStyle:                 cfg.UsePathStyle,
		Credentials:                  creds,
		RequestChecksumCalculation:   aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation:   aws.ResponseChecksumValidationWhenRequired,
	})

	return &S3Store{
		client: client,
		bucket: bucket,
	}, nil
}

// EnsureBucket verifica la existencia del bucket configurado y lo crea si no existe.
func (s *S3Store) EnsureBucket(ctx context.Context) error {
	_, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{
		Bucket: aws.String(s.bucket),
	})
	if err == nil {
		return nil
	}
	if !isS3NotFound(err) {
		return fmt.Errorf("%w: no se pudo verificar bucket S3: %w", ErrUnavailable, err)
	}

	_, createErr := s.client.CreateBucket(ctx, &s3.CreateBucketInput{
		Bucket: aws.String(s.bucket),
	})
	if createErr == nil {
		return nil
	}
	var alreadyOwned *types.BucketAlreadyOwnedByYou
	var alreadyExists *types.BucketAlreadyExists
	if errors.As(createErr, &alreadyOwned) || errors.As(createErr, &alreadyExists) {
		return nil
	}
	return fmt.Errorf("%w: no se pudo crear bucket S3: %w", ErrUnavailable, createErr)
}

// Put valida orgID/relPrefix, escribe el flujo a un archivo temporal acotado a maxBytes,
// calcula SHA-256 en servidor y sube el objeto a <org_id>/<relPrefix>/<sha256>.
func (s *S3Store) Put(ctx context.Context, orgID uuid.UUID, relPrefix string, body io.Reader, maxBytes int64, contentType string) (PutResult, error) {
	if orgID == uuid.Nil {
		return PutResult{}, ErrInvalidOrgID
	}
	if err := validateRelPath(relPrefix); err != nil {
		return PutResult{}, err
	}

	sf, err := spoolToTempFile(body, maxBytes)
	if err != nil {
		return PutResult{}, err
	}
	defer sf.cleanup()

	fullKey, err := buildFullKey(orgID, relPrefix, sf.sha256Hex)
	if err != nil {
		return PutResult{}, err
	}

	return s.putPreparedFile(ctx, fullKey, sf.file, sf.size, sf.sha256Hex, contentType)
}

// PutFile almacena un *os.File ya volcado a disco y hasheado en servidor sin crear otro archivo
// temporal ni recalcular SHA-256. El llamador conserva la responsabilidad de cerrar/eliminar file.
func (s *S3Store) PutFile(ctx context.Context, orgID uuid.UUID, relPrefix string, file *os.File, size int64, sha256Hex, contentType string) (PutResult, error) {
	if file == nil || size <= 0 {
		return PutResult{}, ErrEmptyBody
	}
	fullKey, err := buildFullKey(orgID, relPrefix, sha256Hex)
	if err != nil {
		return PutResult{}, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return PutResult{}, fmt.Errorf("blobs: error al rebobinar archivo para S3: %w", err)
	}
	return s.putPreparedFile(ctx, fullKey, file, size, sha256Hex, contentType)
}

func (s *S3Store) putPreparedFile(ctx context.Context, fullKey string, file *os.File, size int64, sha256Hex, contentType string) (PutResult, error) {
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = "application/octet-stream"
	}

	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(fullKey),
		Body:          file,
		ContentLength: aws.Int64(size),
		ContentType:   aws.String(ct),
	})
	if err != nil {
		return PutResult{}, fmt.Errorf("%w: error al subir objeto a S3: %w", ErrUnavailable, err)
	}

	return PutResult{
		Key:         fullKey,
		SHA256Hex:   sha256Hex,
		SizeBytes:   size,
		ContentType: ct,
	}, nil
}

// Get valida el prefijo <org_id>/ antes de invocar a S3 y retorna el cuerpo del objeto.
func (s *S3Store) Get(ctx context.Context, orgID uuid.UUID, fullKey string) (GetResult, error) {
	if err := validateOrgKey(orgID, fullKey); err != nil {
		return GetResult{}, err
	}

	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(fullKey),
	})
	if err != nil {
		if isS3NotFound(err) {
			return GetResult{}, ErrNotFound
		}
		return GetResult{}, fmt.Errorf("%w: error al obtener objeto de S3: %w", ErrUnavailable, err)
	}

	var size int64
	if out.ContentLength != nil {
		size = *out.ContentLength
	}
	ct := ""
	if out.ContentType != nil {
		ct = *out.ContentType
	}
	return GetResult{
		Body:        out.Body,
		SizeBytes:   size,
		ContentType: ct,
	}, nil
}

// Delete valida el prefijo <org_id>/ antes de invocar a S3 e ignora objetos inexistentes.
func (s *S3Store) Delete(ctx context.Context, orgID uuid.UUID, fullKey string) error {
	if err := validateOrgKey(orgID, fullKey); err != nil {
		return err
	}

	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(fullKey),
	})
	if err != nil {
		if isS3NotFound(err) {
			return nil
		}
		return fmt.Errorf("%w: error al eliminar objeto de S3: %w", ErrUnavailable, err)
	}
	return nil
}

func isS3NotFound(err error) bool {
	var noSuchKey *types.NoSuchKey
	var notFound *types.NotFound
	var noSuchBucket *types.NoSuchBucket
	if errors.As(err, &noSuchKey) || errors.As(err, &notFound) || errors.As(err, &noSuchBucket) {
		return true
	}
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NoSuchBucket", "NotFound":
			return true
		}
	}
	return false
}
