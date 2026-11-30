package tests_test

import (
	"testing"
	"time"

	"isp-config-service/domain"

	"github.com/stretchr/testify/require"
	"github.com/txix-open/isp-kit/cluster"
	"github.com/txix-open/isp-kit/grpc/client"
)

type auditUiConfig struct {
	Secrets string `schemaGen:"uiExposed"`
	Token   string `schemaGen:"sensitive"`
	Plain   string
}

//nolint:funlen,paralleltest
func TestAuditApi(t *testing.T) {
	require := require.New(t)
	logger := setupTest(t)

	apiCli, err := client.Default()
	require.NoError(err)
	apiCli.Upgrade([]string{"127.0.0.1:9002"})

	// Variables: one SECRET, one TEXT.
	err = apiCli.Invoke("config/variable/upsert").
		JsonRequestBody([]domain.UpsertVariableRequest{
			{Name: "audSecret", Description: "test", Type: "SECRET", Value: "top-secret"},
			{Name: "audText", Description: "test", Type: "TEXT", Value: "visible"},
		}).
		Do(t.Context())
	require.NoError(err)

	// Module A: the initial config references the SECRET variable in the
	// ui-exposed field and holds a plain value in the sensitive field. The
	// initial config is persisted as is — it is the pipeline bootstrap.
	clientA := newClusterClientWith(
		t,
		"AuditA",
		"10.2.9.41",
		auditUiConfig{},
		[]byte(`{"secrets":"_Var(audSecret)","token":"legacy-pass","plain":"p"}`),
		nil,
		logger,
	)
	go func() {
		handler := cluster.NewEventHandler()
		err := clientA.Run(t.Context(), handler)
		require.NoError(err) //nolint:testifylint
	}()

	// Module B: a compliant config — a TEXT reference in the ui-exposed
	// field and a single SECRET reference in the sensitive field.
	clientB := newClusterClientWith(
		t,
		"AuditB",
		"10.2.9.42",
		auditUiConfig{},
		[]byte(`{"secrets":"_Var(audText)","token":"_Var(audSecret)","plain":"p"}`),
		nil,
		logger,
	)
	go func() {
		handler := cluster.NewEventHandler()
		err := clientB.Run(t.Context(), handler)
		_ = err
	}()
	time.Sleep(3 * time.Second)

	// The report over every module covers only the violating module.
	var all []domain.AuditViolation
	err = apiCli.Invoke("config/config/audit").
		JsonRequestBody(domain.AuditRequest{}).
		JsonResponseBody(&all).
		Do(t.Context())
	require.NoError(err)
	require.Equal(
		[]domain.AuditViolation{
			{Module: "AuditA", Path: "secrets", Variables: []string{"audSecret"}, Reason: "secret variable in ui-exposed field"},
			{Module: "AuditA", Path: "token", Variables: []string{}, Reason: "plain value in sensitive field"},
		},
		all,
	)

	// The report filtered by module name.
	var byName []domain.AuditViolation
	err = apiCli.Invoke("config/config/audit").
		JsonRequestBody(domain.AuditRequest{ModuleName: "AuditA"}).
		JsonResponseBody(&byName).
		Do(t.Context())
	require.NoError(err)
	require.Len(byName, 2)
	require.Equal("AuditA", byName[0].Module)

	// The compliant module yields no violations.
	var compliant []domain.AuditViolation
	err = apiCli.Invoke("config/config/audit").
		JsonRequestBody(domain.AuditRequest{ModuleName: "AuditB"}).
		JsonResponseBody(&compliant).
		Do(t.Context())
	require.NoError(err)
	require.Empty(compliant)

	// An unknown module name matches nothing.
	var absent []domain.AuditViolation
	err = apiCli.Invoke("config/config/audit").
		JsonRequestBody(domain.AuditRequest{ModuleName: "Absent"}).
		JsonResponseBody(&absent).
		Do(t.Context())
	require.NoError(err)
	require.Empty(absent)
}
