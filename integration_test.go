package reroute

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

type IntegrationSuite struct {
	suite.Suite

	nginx    *nginxContainer
	endpoint string
	host     string
	port     string
}

type nginxContainer struct {
	testcontainers.Container
	URI string
}

func TestIntegrationSuite(t *testing.T) {
	suite.Run(t, new(IntegrationSuite))
}

func (s *IntegrationSuite) SetupSuite() {
	if testing.Short() {
		s.T().Skip("skipping integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	nginxC, err := startNginxContainer(ctx)
	testcontainers.CleanupContainer(s.T(), nginxC)
	require.NoError(s.T(), err)

	s.nginx = nginxC
	s.endpoint = nginxC.URI

	parsedEndpoint, err := url.Parse(s.endpoint)
	require.NoError(s.T(), err)

	s.host = parsedEndpoint.Hostname()
	s.port = parsedEndpoint.Port()

	require.NotEmpty(s.T(), s.host)
	require.NotEmpty(s.T(), s.port)
}

func (s *IntegrationSuite) TestReroutesToReachableNginxFallback() {
	// Arrange
	reRouter, err := New(nil, "127.0.0.1:1", []string{s.endpoint})
	require.NoError(s.T(), err)

	req, err := http.NewRequestWithContext(s.T().Context(), http.MethodGet, "http://127.0.0.1:1", http.NoBody)
	require.NoError(s.T(), err)

	client := &http.Client{Timeout: timeout, Transport: reRouter}

	// Act
	res, err := client.Do(req)

	// Assert
	require.NoError(s.T(), err)
	defer res.Body.Close()

	assert.Equal(s.T(), http.StatusOK, res.StatusCode)
	assert.Equal(s.T(), s.endpoint, res.Request.URL.String())
}

func startNginxContainer(ctx context.Context) (*nginxContainer, error) {
	ctr, err := testcontainers.Run(
		ctx,
		"nginx",
		testcontainers.WithExposedPorts("80/tcp"),
		testcontainers.WithWaitStrategy(wait.ForHTTP("/").WithStartupTimeout(10*time.Second)),
	)

	var nginxC *nginxContainer
	if ctr != nil {
		nginxC = &nginxContainer{Container: ctr}
	}

	if err != nil {
		return nginxC, err
	}

	endpoint, err := ctr.PortEndpoint(ctx, "80", "http")
	if err != nil {
		return nginxC, err
	}

	nginxC.URI = endpoint

	return nginxC, nil
}
