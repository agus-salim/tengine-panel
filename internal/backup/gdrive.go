package backup

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type GDriveConfig struct {
	Enabled            bool   `json:"enabled"`
	AuthMode           string `json:"auth_mode"` // service_account | oauth2
	FolderID           string `json:"folder_id"`
	ServiceAccountJSON string `json:"service_account_json"`
	ClientID           string `json:"client_id"`
	ClientSecret       string `json:"client_secret"`
	RefreshToken       string `json:"refresh_token"`
}

type DriveFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type serviceAccountKey struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// getAccessToken obtains a short-lived Google OAuth2 access token via Service Account JWT or Refresh Token.
func getAccessToken(cfg GDriveConfig) (string, error) {
	switch cfg.AuthMode {
	case "service_account":
		return tokenFromServiceAccount(cfg.ServiceAccountJSON)
	case "oauth2":
		cid, csec := ResolveOAuthClient(cfg.ClientID, cfg.ClientSecret)
		return tokenFromRefresh(cid, csec, cfg.RefreshToken)
	default:
		return "", errors.New("mode autentikasi Google Drive tidak valid")
	}
}

func tokenFromServiceAccount(rawJSON string) (string, error) {
	var sa serviceAccountKey
	if err := json.Unmarshal([]byte(rawJSON), &sa); err != nil {
		return "", fmt.Errorf("JSON Service Account tidak valid: %w", err)
	}
	if sa.ClientEmail == "" || sa.PrivateKey == "" {
		return "", errors.New("client_email atau private_key kosong")
	}
	tokenURI := sa.TokenURI
	if tokenURI == "" {
		tokenURI = "https://oauth2.googleapis.com/token"
	}

	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return "", errors.New("private_key PEM tidak valid")
	}
	keyAny, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("parse private key: %w", err)
	}
	rsaKey, ok := keyAny.(*rsa.PrivateKey)
	if !ok {
		return "", errors.New("private key bukan RSA")
	}

	now := time.Now().Unix()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claimsMap := map[string]any{
		"iss":   sa.ClientEmail,
		"scope": "https://www.googleapis.com/auth/drive.file https://www.googleapis.com/auth/drive.readonly",
		"aud":   tokenURI,
		"iat":   now,
		"exp":   now + 3600,
	}
	claimsBytes, _ := json.Marshal(claimsMap)
	claims := base64.RawURLEncoding.EncodeToString(claimsBytes)
	unsigned := header + "." + claims

	h := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, h[:])
	if err != nil {
		return "", err
	}
	jwt := unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)

	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {jwt},
	}
	return postTokenForm(tokenURI, form)
}

func tokenFromRefresh(clientID, clientSecret, refreshToken string) (string, error) {
	if clientID == "" || clientSecret == "" || refreshToken == "" {
		return "", errors.New("Client ID, Client Secret, dan Refresh Token wajib diisi")
	}
	form := url.Values{
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"refresh_token": {refreshToken},
		"grant_type":    {"refresh_token"},
	}
	return postTokenForm("https://oauth2.googleapis.com/token", form)
}

func postTokenForm(endpoint string, form url.Values) (string, error) {
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.PostForm(endpoint, form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("oauth token error (%d): %s", resp.StatusCode, string(body))
	}
	var res struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return "", err
	}
	if res.AccessToken == "" {
		return "", errors.New("access_token kosong dari Google OAuth2")
	}
	return res.AccessToken, nil
}

// TestDriveConnection verifies credentials and returns available Drive folders.
func TestDriveConnection(cfg GDriveConfig) ([]DriveFolder, error) {
	tok, err := getAccessToken(cfg)
	if err != nil {
		return nil, err
	}
	q := url.QueryEscape("mimeType='application/vnd.google-apps.folder' and trashed=false")
	reqURL := "https://www.googleapis.com/drive/v3/files?q=" + q + "&fields=files(id,name)&pageSize=50"
	req, _ := http.NewRequest(http.MethodGet, reqURL, nil)
	req.Header.Set("Authorization", "Bearer "+tok)

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("drive API error (%d): %s", resp.StatusCode, string(body))
	}
	var out struct {
		Files []DriveFolder `json:"files"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}

// CreateDriveFolder creates a folder in Google Drive and returns its ID & Name.
func CreateDriveFolder(cfg GDriveConfig, name string) (*DriveFolder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Tengine Panel Backups"
	}
	tok, err := getAccessToken(cfg)
	if err != nil {
		return nil, err
	}
	payload, _ := json.Marshal(map[string]any{
		"name":     name,
		"mimeType": "application/vnd.google-apps.folder",
	})
	req, _ := http.NewRequest(http.MethodPost, "https://www.googleapis.com/drive/v3/files?fields=id,name", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gagal membuat folder Drive (%d): %s", resp.StatusCode, string(body))
	}
	var f DriveFolder
	if err := json.Unmarshal(body, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// UploadToDrive uploads a local backup archive to Google Drive and returns the remote file ID.
func UploadToDrive(cfg GDriveConfig, filePath string) (string, error) {
	tok, err := getAccessToken(cfg)
	if err != nil {
		return "", err
	}

	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	meta := map[string]any{
		"name": filepath.Base(filePath),
	}
	if strings.TrimSpace(cfg.FolderID) != "" {
		meta["parents"] = []string{strings.TrimSpace(cfg.FolderID)}
	}
	metaJSON, _ := json.Marshal(meta)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	metaHeader := make(textproto.MIMEHeader)
	metaHeader.Set("Content-Type", "application/json; charset=UTF-8")
	metaPart, err := mw.CreatePart(metaHeader)
	if err != nil {
		return "", err
	}
	_, _ = metaPart.Write(metaJSON)

	fileHeader := make(textproto.MIMEHeader)
	fileHeader.Set("Content-Type", "application/gzip")
	filePart, err := mw.CreatePart(fileHeader)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(filePart, f); err != nil {
		return "", err
	}
	_ = mw.Close()

	req, err := http.NewRequest(
		http.MethodPost,
		"https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id",
		&body,
	)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "multipart/related; boundary="+mw.Boundary())

	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("upload gagal (%d): %s", resp.StatusCode, string(respBody))
	}
	var res struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBody, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

type DeviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURL string `json:"verification_url"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// ResolveOAuthClient returns explicit client credentials or falls back to environment variables.
func ResolveOAuthClient(clientID, clientSecret string) (string, string) {
	id := strings.TrimSpace(clientID)
	sec := strings.TrimSpace(clientSecret)
	if id == "" {
		id = strings.TrimSpace(os.Getenv("TENGINE_GDRIVE_CLIENT_ID"))
	}
	if sec == "" {
		sec = strings.TrimSpace(os.Getenv("TENGINE_GDRIVE_CLIENT_SECRET"))
	}
	return id, sec
}

// RequestDeviceCode starts the Google OAuth2 Device Authorization Flow (TV & Limited-Input Devices).
func RequestDeviceCode(clientID string) (*DeviceCodeResponse, error) {
	clientID, _ = ResolveOAuthClient(clientID, "")
	if clientID == "" {
		return nil, errors.New("OAuth Client ID wajib diisi (buka Pengaturan Kredensial OAuth atau setel env TENGINE_GDRIVE_CLIENT_ID)")
	}
	form := url.Values{
		"client_id": {clientID},
		"scope":     {"https://www.googleapis.com/auth/drive.file"},
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.PostForm("https://oauth2.googleapis.com/device/code", form)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("gagal generate confirmation code (%d): %s", resp.StatusCode, string(body))
	}
	var out DeviceCodeResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if out.Interval <= 0 {
		out.Interval = 5
	}
	return &out, nil
}

// PollDeviceToken exchanges a device_code for a refresh_token once the user approves in browser.
func PollDeviceToken(clientID, clientSecret, deviceCode string) (refreshToken string, pending bool, err error) {
	clientID, clientSecret = ResolveOAuthClient(clientID, clientSecret)
	form := url.Values{
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"device_code":   {strings.TrimSpace(deviceCode)},
		"grant_type":    {"urn:ietf:params:oauth:grant-type:device_code"},
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.PostForm("https://oauth2.googleapis.com/token", form)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var res struct {
		RefreshToken string `json:"refresh_token"`
		Error        string `json:"error"`
		ErrorDesc    string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &res)

	if resp.StatusCode >= 300 {
		if res.Error == "authorization_pending" || res.Error == "slow_down" {
			return "", true, nil
		}
		if res.ErrorDesc != "" {
			return "", false, errors.New(res.ErrorDesc)
		}
		return "", false, fmt.Errorf("oauth error (%d): %s", resp.StatusCode, string(body))
	}
	if res.RefreshToken == "" {
		return "", false, errors.New("refresh_token tidak diterima dari Google")
	}
	return res.RefreshToken, false, nil
}
