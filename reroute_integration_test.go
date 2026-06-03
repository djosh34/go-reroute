package reroute

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const nginxProxyConfig = `
server {
    listen 8081;

    location / {
        return 200 "nginx reverse proxy backend reached\n";
    }
}

server {
    listen 8080 default_server;
    return 400;
}

server {
    listen 8080;
    server_name working-3.test;

    location / {
        proxy_pass http://127.0.0.1:8081;
    }
}
`

func TestReRouter_Integration_NginxProxyAcceptsDefaultHost(t *testing.T) {
	t.Parallel()
	// Arrange
	nginxAddr := startNginxProxy(t)
	transport := hostMappingTransport(map[string]string{
		"working-3.test": nginxAddr,
	})

	workingHost := net.JoinHostPort("working-3.test", nginxPort(nginxAddr))
	workingURL := "http://" + workingHost

	reRouter, err := New(transport, workingURL, []string{})
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, workingURL, http.NoBody)
	require.NoError(t, err)
	req.Host = workingHost

	client := &http.Client{Timeout: timeout, Transport: reRouter}

	// Act
	res, err := client.Do(req)

	// Assert
	require.NoError(t, err)
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode)
	assert.Contains(t, string(body), "nginx reverse proxy backend reached")
}

func TestReRouter_Integration_NginxProxyRejectsFallbackWithStaleHost(t *testing.T) {
	t.Parallel()
	// Arrange
	nginxAddr := startNginxProxy(t)
	nginxPort := nginxPort(nginxAddr)
	transport := hostMappingTransport(map[string]string{
		"not-working-1.test": "127.0.0.1:1",
		"working-3.test":     nginxAddr,
	})

	primaryHost := net.JoinHostPort("not-working-1.test", nginxPort)
	workingHost := net.JoinHostPort("working-3.test", nginxPort)
	primaryURL := "http://" + primaryHost
	workingURL := "http://" + workingHost

	reRouter, err := New(transport, primaryURL, []string{workingURL})
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, primaryURL, http.NoBody)
	require.NoError(t, err)
	req.Host = primaryHost

	client := &http.Client{Timeout: timeout, Transport: reRouter}

	// Act
	res, err := client.Do(req)

	// Assert
	require.NoError(t, err)
	defer res.Body.Close()

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	assert.Equal(t, http.StatusOK, res.StatusCode, "Nginx returned %d with body: %s", res.StatusCode, string(body))
	assert.Contains(t, string(body), "nginx reverse proxy backend reached")
}

func startNginxProxy(t *testing.T) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)

	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "nginx:1.27-alpine",
			ExposedPorts: []string{"8080/tcp"},
			Files: []testcontainers.ContainerFile{
				{
					Reader:            strings.NewReader(nginxProxyConfig),
					ContainerFilePath: "/etc/nginx/conf.d/default.conf",
					FileMode:          0o644,
				},
			},
			WaitingFor: wait.ForListeningPort("8080/tcp"),
		},
		Started: true,
	})
	require.NoError(t, err)

	t.Cleanup(func() {
		terminateCtx, terminateCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer terminateCancel()

		require.NoError(t, container.Terminate(terminateCtx))
	})

	host, err := container.Host(ctx)
	require.NoError(t, err)

	port, err := container.MappedPort(ctx, "8080/tcp")
	require.NoError(t, err)

	return net.JoinHostPort(host, port.Port())
}

func hostMappingTransport(hostMap map[string]string) http.RoundTripper {
	dialer := &net.Dialer{Timeout: timeout}

	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("failed to split dial address %q: %w", addr, err)
			}

			if mappedAddr, ok := hostMap[host]; ok {
				return dialer.DialContext(ctx, network, mappedAddr)
			}

			return dialer.DialContext(ctx, network, addr)
		},
	}
}

func nginxPort(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}

	return port
}
