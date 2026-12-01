package tests_test

import (
	"encoding/json"
	"testing"
	"time"

	"isp-config-service/domain"

	"github.com/stretchr/testify/require"
	"github.com/txix-open/isp-kit/cluster"
	"github.com/txix-open/isp-kit/grpc/client"
	"github.com/txix-open/isp-kit/grpc/isp"
	"google.golang.org/grpc/status"
)

type secretPolicyOauthClient struct {
	ClientId      string
	LoginEndpoint string `schemaGen:"uiExposed"`
}

type secretPolicyOauth struct {
	Clients []secretPolicyOauthClient
}

type secretPolicyConfig struct {
	Secrets string `schemaGen:"uiExposed"`
	Plain   string
	Oauth   secretPolicyOauth
}

type businessError struct {
	ErrorCode    int            `json:"errorCode"`
	ErrorMessage string         `json:"errorMessage"`
	Details      map[string]any `json:"details"`
}

func requireBusinessError(require *require.Assertions, err error, code int) businessError {
	require.Error(err)
	st, ok := status.FromError(err)
	require.True(ok, "expected a gRPC status error, got: %v", err)
	for _, detail := range st.Details() {
		if msg, ok := detail.(*isp.Message); ok {
			body, ok := msg.GetBody().(*isp.Message_BytesBody)
			require.True(ok, "expected a bytes body, got: %T", msg.GetBody())
			var be businessError
			require.NoError(json.Unmarshal(body.BytesBody, &be))
			require.Equal(code, be.ErrorCode, "unexpected error code: %s", body.BytesBody)
			return be
		}
	}
	require.Failf("business error not found in status details", "details: %+v", st.Details())
	return businessError{}
}

//nolint:funlen,paralleltest,testifylint
func TestSecretPolicy(t *testing.T) {
	require := require.New(t)
	logger := setupTest(t)

	apiCli, err := client.Default()
	require.NoError(err)
	apiCli.Upgrade([]string{"127.0.0.1:9002"})

	err = apiCli.Invoke("config/variable/upsert").
		JsonRequestBody([]domain.UpsertVariableRequest{
			{Name: "polSecret", Description: "test", Type: "SECRET", Value: "top-secret"},
			{Name: "polText", Description: "test", Type: "TEXT", Value: "visible"},
		}).
		Do(t.Context())
	require.NoError(err)

	eventHandler := newClusterEventHandler()
	clientA := newClusterClientWith(
		t,
		"SecretPolicyA",
		"10.2.9.31",
		secretPolicyConfig{},
		[]byte(`{"secrets":"_Var(polText)","plain":"p","oauth":{"clients":[{"clientId":"a","loginEndpoint":"_Var(polText)"}]}}`),
		nil,
		logger,
	)
	go func() {
		handler := cluster.NewEventHandler().RemoteConfigReceiver(eventHandler)
		err := clientA.Run(t.Context(), handler)
		require.NoError(err) //nolint:testifylint
	}()
	time.Sleep(3 * time.Second)

	active := domain.Config{}
	err = apiCli.Invoke("config/config/get_active_config_by_module_name").
		JsonRequestBody(domain.GetByModuleNameRequest{ModuleName: "SecretPolicyA"}).
		JsonResponseBody(&active).
		Do(t.Context())
	require.NoError(err)
	require.NotEmpty(active.Id)

	be := requireBusinessError(require,
		apiCli.Invoke("config/config/create_update_config").
			JsonRequestBody(domain.CreateUpdateConfigRequest{
				Id:       active.Id,
				Name:     active.Name,
				ModuleId: active.ModuleId,
				Version:  active.Version,
				Data:     []byte(`{"secrets":"_Var(polSecret)","plain":"p","oauth":{"clients":[{"clientId":"a","loginEndpoint":"_Var(polText)"}]}}`),
			}).
			Do(t.Context()),
		domain.ErrorCodeInvalidConfig)
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polSecret", be.Details["secrets"])

	err = apiCli.Invoke("config/config/get_active_config_by_module_name").
		JsonRequestBody(domain.GetByModuleNameRequest{ModuleName: "SecretPolicyA"}).
		JsonResponseBody(&active).
		Do(t.Context())
	require.NoError(err)
	require.JSONEq(
		`{"secrets":"_Var(polText)","plain":"p","oauth":{"clients":[{"clientId":"a","loginEndpoint":"_Var(polText)"}]}}`,
		string(active.Data))

	be = requireBusinessError(require,
		apiCli.Invoke("config/config/create_update_config").
			JsonRequestBody(domain.CreateUpdateConfigRequest{
				Id:       active.Id,
				Name:     active.Name,
				ModuleId: active.ModuleId,
				Version:  active.Version,
				Data:     []byte(`{"secrets":"_Var(polSecret)","plain":"p"}`),
				Unsafe:   true,
			}).
			Do(t.Context()),
		domain.ErrorCodeInvalidConfig)
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polSecret", be.Details["secrets"])

	be = requireBusinessError(require,
		apiCli.Invoke("config/config/create_update_config").
			JsonRequestBody(domain.CreateUpdateConfigRequest{
				Name:     "policy-insert",
				ModuleId: active.ModuleId,
				Data:     []byte(`{"secrets":"_Var(polSecret)"}`),
			}).
			Do(t.Context()),
		domain.ErrorCodeInvalidConfig)
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polSecret", be.Details["secrets"])

	be = requireBusinessError(require,
		apiCli.Invoke("config/config/create_update_config").
			JsonRequestBody(domain.CreateUpdateConfigRequest{
				Id:       active.Id,
				Name:     active.Name,
				ModuleId: active.ModuleId,
				Version:  active.Version,
				Data:     []byte(`{"secrets":"s","plain":"p","oauth":{"clients":[{"clientId":"a","loginEndpoint":"_Var(polSecret)"}]}}`),
			}).
			Do(t.Context()),
		domain.ErrorCodeInvalidConfig)
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polSecret", be.Details["oauth.clients.0.loginEndpoint"])

	err = apiCli.Invoke("config/config/create_update_config").
		JsonRequestBody(domain.CreateUpdateConfigRequest{
			Id:       active.Id,
			Name:     active.Name,
			ModuleId: active.ModuleId,
			Version:  active.Version,
			Data:     []byte(`{"secrets":"s","plain":"_Var(polSecret)","oauth":{"clients":[{"clientId":"a","loginEndpoint":"x"}]}}`),
		}).
		Do(t.Context())
	require.NoError(err)

	active = domain.Config{}
	err = apiCli.Invoke("config/config/get_active_config_by_module_name").
		JsonRequestBody(domain.GetByModuleNameRequest{ModuleName: "SecretPolicyA"}).
		JsonResponseBody(&active).
		Do(t.Context())
	require.NoError(err)
	err = apiCli.Invoke("config/config/create_update_config").
		JsonRequestBody(domain.CreateUpdateConfigRequest{
			Id:       active.Id,
			Name:     active.Name,
			ModuleId: active.ModuleId,
			Version:  active.Version,
			Data:     []byte(`{"secrets":"_Var(polText)","plain":"p","oauth":{"clients":[{"clientId":"a","loginEndpoint":"_Var(polText)"}]}}`),
		}).
		Do(t.Context())
	require.NoError(err)

	err = apiCli.Invoke("config/config/sync").
		JsonRequestBody(domain.SyncConfigRequest{ModuleName: "SecretPolicyA"}).
		Do(t.Context())
	require.NoError(err)
	time.Sleep(3 * time.Second)
	require.GreaterOrEqual(len(eventHandler.ReceivedConfigs()), 2)
	pushedBefore := len(eventHandler.ReceivedConfigs())

	err = apiCli.Invoke("config/variable/upsert").
		JsonRequestBody([]domain.UpsertVariableRequest{{
			Name: "polText", Description: "test", Type: "SECRET", Value: "now-secret",
		}}).
		Do(t.Context())
	require.NoError(err)
	time.Sleep(3 * time.Second)
	require.Greater(len(eventHandler.ReceivedConfigs()), pushedBefore)

	be = requireBusinessError(require,
		apiCli.Invoke("config/config/sync").
			JsonRequestBody(domain.SyncConfigRequest{ModuleName: "SecretPolicyA"}).
			Do(t.Context()),
		domain.ErrorCodeInvalidConfig)
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polText", be.Details["secrets"])
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polText", be.Details["oauth.clients.0.loginEndpoint"])

	time.Sleep(3 * time.Second)
	require.Len(eventHandler.ReceivedConfigs(), pushedBefore+1)

	clientB := newClusterClientWith(
		t,
		"SecretPolicyB",
		"10.2.9.32",
		secretPolicyConfig{},
		[]byte(`{"secrets":"_Var(polSecret)","plain":"p","oauth":{"clients":[]}}`),
		nil,
		logger,
	)
	go func() {
		handler := cluster.NewEventHandler()
		err := clientB.Run(t.Context(), handler)
		_ = err
	}()
	time.Sleep(3 * time.Second)

	initial := domain.Config{}
	err = apiCli.Invoke("config/config/get_active_config_by_module_name").
		JsonRequestBody(domain.GetByModuleNameRequest{ModuleName: "SecretPolicyB"}).
		JsonResponseBody(&initial).
		Do(t.Context())
	require.NoError(err)
	require.Contains(string(initial.Data), "_Var(polSecret)")

	be = requireBusinessError(require,
		apiCli.Invoke("config/config/create_update_config").
			JsonRequestBody(domain.CreateUpdateConfigRequest{
				Name:     "policy-no-schema",
				ModuleId: "00000000-0000-0000-0000-000000000000",
				Data:     []byte(`{"secrets":"_Var(polSecret)"}`),
			}).
			Do(t.Context()),
		domain.ErrorCodeSchemaNotFound)
	require.Empty(be.Details)

	var marked domain.CreateUpdateConfigResponse
	err = apiCli.Invoke("config/config/create_update_config").
		JsonRequestBody(domain.CreateUpdateConfigRequest{
			Name:     "policy-mark",
			ModuleId: active.ModuleId,
			Data:     []byte(`{"secrets":"s","plain":"p","oauth":{"clients":[{"clientId":"a","loginEndpoint":"x"}]}}`),
		}).
		JsonResponseBody(&marked).
		Do(t.Context())
	require.NoError(err)
	require.NotEmpty(marked.Id)

	err = apiCli.Invoke("config/config/mark_config_as_active").
		JsonRequestBody(domain.IdRequest{Id: marked.Id}).
		Do(t.Context())
	require.NoError(err)

	be = requireBusinessError(require,
		apiCli.Invoke("config/config/mark_config_as_active").
			JsonRequestBody(domain.IdRequest{Id: active.Id}).
			Do(t.Context()),
		domain.ErrorCodeInvalidConfig)
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polText", be.Details["secrets"])
	require.Equal("UI-exposed field must not reference a variable of type SECRET: polText", be.Details["oauth.clients.0.loginEndpoint"])

	fetched := domain.Config{}
	err = apiCli.Invoke("config/config/get_active_config_by_module_name").
		JsonRequestBody(domain.GetByModuleNameRequest{ModuleName: "SecretPolicyA"}).
		JsonResponseBody(&fetched).
		Do(t.Context())
	require.NoError(err)
	require.Equal(marked.Id, fetched.Id)
}
