package firefoxaddons

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func officialURL(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && (u.Port() == "" || u.Port() == "443") && (host == "mozilla.org" || strings.HasSuffix(host, ".mozilla.org") || host == "mozilla.net" || strings.HasSuffix(host, ".mozilla.net"))
}
func allowRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 || !officialURL(req.URL) {
		return errors.New("refusing unofficial or excessive download redirect")
	}
	return nil
}
func downloadOnce(client *http.Client, target string, limit int64) (data []byte, retry bool, err error) {
	u, err := url.Parse(target)
	if err != nil || !officialURL(u) {
		return nil, false, errors.New("expected official HTTPS download URL")
	}
	response, err := client.Get(target)
	if err != nil {
		return nil, true, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, response.StatusCode == 408 || response.StatusCode == 429 || response.StatusCode >= 500, fmt.Errorf("HTTP download returned %d", response.StatusCode)
	}
	if response.ContentLength > limit {
		return nil, false, errors.New("download exceeds size limit")
	}
	data, err = readBounded(response.Body, limit)
	return data, false, err
}
func download(target string) ([]byte, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	client := &http.Client{Transport: tr, Timeout: 90 * time.Second, CheckRedirect: allowRedirect}
	defer tr.CloseIdleConnections()
	for attempt := 0; ; attempt++ {
		data, retry, err := downloadOnce(client, target, maxBytes)
		if err == nil || !retry || attempt == 2 {
			return data, err
		}
		time.Sleep(2 * time.Second)
	}
}
