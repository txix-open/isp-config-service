package api

import (
	"context"
	"time"

	"isp-config-service/domain"
	"isp-config-service/entity"
	"isp-config-service/entity/xtypes"

	"github.com/google/uuid"
	"github.com/txix-open/go-cmp/cmp"
	"github.com/txix-open/isp-kit/errors"
	"github.com/txix-open/isp-kit/json"
	"github.com/txix-open/isp-kit/log"
	"github.com/xeipuuv/gojsonschema"
)

type ConfigRepo interface {
	GetActive(ctx context.Context, moduleId string) (*entity.Config, error)
	GetByModuleId(ctx context.Context, moduleId string) ([]entity.Config, error)
	GetById(ctx context.Context, id string) (*entity.Config, error)
	DeleteNonActiveById(ctx context.Context, id string) (bool, error)
	Insert(ctx context.Context, cfg entity.Config) error
	UpdateByVersion(ctx context.Context, cfg entity.Config) (bool, error)
	SetActive(ctx context.Context, configId string, active xtypes.Bool) error
	UpdateConfigName(ctx context.Context, req domain.UpdateConfigNameRequest) (bool, error)
}

type EventRepo interface {
	Insert(ctx context.Context, event entity.Event) error
}

type ConfigHistoryService interface {
	OnUpdateConfig(ctx context.Context, oldConfig entity.Config) error
}

type VariableService interface {
	ExtractVariables(ctx context.Context, configId string, input []byte) (*domain.VariableExtractionResult, error)
	SaveVariableLinks(ctx context.Context, configId string, links []entity.ConfigHasVariable) error
}

type ModuleService interface {
	FilterSecretParams(ctx context.Context, config json.RawMessage, moduleId string) error
	Audit(ctx context.Context, moduleName string) ([]domain.AuditViolation, error)
}

type Config struct {
	configRepo           ConfigRepo
	moduleRepo           ModuleRepo
	moduleService        ModuleService
	schemaRepo           SchemaRepo
	eventRepo            EventRepo
	configHistoryService ConfigHistoryService
	variableService      VariableService
	logger               log.Logger
}

func NewConfig(
	configRepo ConfigRepo,
	moduleRepo ModuleRepo,
	moduleService ModuleService,
	schemaRepo SchemaRepo,
	eventRepo EventRepo,
	configHistoryService ConfigHistoryService,
	variableService VariableService,
	logger log.Logger,
) Config {
	return Config{
		configRepo:           configRepo,
		moduleRepo:           moduleRepo,
		moduleService:        moduleService,
		schemaRepo:           schemaRepo,
		eventRepo:            eventRepo,
		configHistoryService: configHistoryService,
		variableService:      variableService,
		logger:               logger,
	}
}

func (c Config) GetActiveConfigByModuleName(ctx context.Context, moduleName string) (*domain.Config, error) {
	modules, err := c.moduleRepo.GetByNames(ctx, []string{moduleName})
	if err != nil {
		return nil, errors.WithMessage(err, "get config by module name")
	}
	if len(modules) == 0 {
		return nil, entity.ErrModuleNotFound
	}

	moduleId := modules[0].Id
	config, err := c.configRepo.GetActive(ctx, moduleId)
	if err != nil {
		return nil, errors.WithMessage(err, "get active config")
	}
	if config == nil {
		return nil, entity.ErrConfigNotFound
	}

	return new(configToDto(*config, nil)), nil
}

func (c Config) GetConfigsByModuleId(ctx context.Context, moduleId string) ([]domain.Config, error) {
	configs, err := c.configRepo.GetByModuleId(ctx, moduleId)
	if err != nil {
		return nil, errors.WithMessage(err, "get configs by module id")
	}
	if len(configs) == 0 {
		return make([]domain.Config, 0), nil
	}

	schema, err := c.schemaRepo.GetByModuleId(ctx, moduleId)
	if err != nil {
		return nil, errors.WithMessage(err, "get config schema by module id")
	}
	var jsonSchema []byte
	if schema != nil {
		jsonSchema = schema.Data
	}

	result := make([]domain.Config, 0)
	for _, config := range configs {
		result = append(result, configToDto(config, jsonSchema))
	}

	return result, nil
}

func (c Config) CreateUpdateConfig(
	ctx context.Context,
	adminId int,
	req domain.CreateUpdateConfigRequest,
) (*domain.CreateUpdateConfigResponse, error) {
	err := c.moduleService.FilterSecretParams(ctx, req.Data, req.ModuleId)
	if err != nil {
		return nil, errors.WithMessage(err, "filter secret params")
	}

	if !req.Unsafe {
		err = c.validateConfigUpdate(ctx, req.ModuleId, req.Data)
		if err != nil {
			return nil, errors.WithMessage(err, "validate config")
		}
	}

	if req.Id == "" {
		newConfig, err := c.insertNewConfig(ctx, adminId, req)
		return &domain.CreateUpdateConfigResponse{
			Config: newConfig, IsChanged: true}, err
	}

	return c.updateConfig(ctx, adminId, req)
}

func (c Config) GetConfigById(ctx context.Context, configId string) (*domain.Config, error) {
	config, err := c.configRepo.GetById(ctx, configId)
	if err != nil {
		return nil, errors.WithMessage(err, "get config by id")
	}
	if config == nil {
		return nil, entity.ErrConfigNotFound
	}

	return new(configToDto(*config, nil)), nil
}

func (c Config) MarkConfigAsActive(ctx context.Context, configId string) error {
	cfg, err := c.configRepo.GetById(ctx, configId)
	if err != nil {
		return errors.WithMessage(err, "get config by id")
	}
	if cfg == nil {
		return entity.ErrConfigNotFound
	}

	err = c.moduleService.FilterSecretParams(ctx, cfg.Data, cfg.ModuleId)
	if err != nil {
		return errors.WithMessage(err, "filter secret params")
	}

	currentActiveConfig, err := c.configRepo.GetActive(ctx, cfg.ModuleId)
	if err != nil {
		return errors.WithMessage(err, "get active config")
	}
	if currentActiveConfig != nil {
		err := c.configRepo.SetActive(ctx, currentActiveConfig.Id, false)
		if err != nil {
			return errors.WithMessage(err, "deactivate config")
		}
	}

	err = c.configRepo.SetActive(ctx, configId, true)
	if err != nil {
		return errors.WithMessage(err, "set active config")
	}

	err = c.emitChangeActiveConfigEvent(ctx, cfg.ModuleId)
	if err != nil {
		return errors.WithMessage(err, "emit change active config event")
	}

	return nil
}

func (c Config) DeleteConfig(ctx context.Context, configId string) error {
	deleted, err := c.configRepo.DeleteNonActiveById(ctx, configId)
	if err != nil {
		return errors.WithMessage(err, "delete config")
	}
	if !deleted {
		return entity.ErrConfigNotFoundOrActive
	}
	return nil
}

func (c Config) UpdateConfigName(ctx context.Context, req domain.UpdateConfigNameRequest) error {
	exist, err := c.configRepo.UpdateConfigName(ctx, req)
	if err != nil {
		return errors.WithMessage(err, "update config name")
	}
	if !exist {
		return entity.ErrConfigNotFound
	}

	return nil
}

func (c Config) SyncConfig(ctx context.Context, moduleName string) error {
	modules, err := c.moduleRepo.GetByNames(ctx, []string{moduleName})
	if err != nil {
		return errors.WithMessage(err, "get config by module name")
	}
	if len(modules) == 0 {
		return entity.ErrModuleNotFound
	}

	moduleId := modules[0].Id

	activeConfig, err := c.configRepo.GetActive(ctx, moduleId)
	if err != nil {
		return errors.WithMessage(err, "get active config")
	}
	if activeConfig == nil {
		return entity.ErrConfigNotFound
	}

	err = c.moduleService.FilterSecretParams(ctx, activeConfig.Data, moduleId)
	if err != nil {
		return errors.WithMessage(err, "filter secret params")
	}

	err = c.emitChangeActiveConfigEvent(ctx, moduleId)
	if err != nil {
		return errors.WithMessage(err, "emit change active config event")
	}

	return nil
}

// Audit reports the secret policy violations of the active configs. An empty
// moduleName reports every module.
func (c Config) Audit(ctx context.Context, moduleName string) ([]domain.AuditViolation, error) {
	violations, err := c.moduleService.Audit(ctx, moduleName)
	if err != nil {
		return nil, errors.WithMessage(err, "audit module configs")
	}
	return violations, nil
}

// updateConfig updates an existing config version, records the history and
// variable links, and emits the active-config change event when needed.
func (c Config) updateConfig(ctx context.Context, adminId int, req domain.CreateUpdateConfigRequest) (*domain.CreateUpdateConfigResponse, error) {
	variableExtractionResult, err := c.extractAndCheckVariables(ctx, req.Id, req.Data)
	if err != nil {
		return nil, errors.WithMessage(err, "extract variables")
	}

	oldConfig, err := c.configRepo.GetById(ctx, req.Id)
	if err != nil {
		return nil, errors.WithMessage(err, "get old config")
	}
	if oldConfig == nil {
		return nil, entity.ErrConfigNotFound
	}

	isMatch, err := isEqualConfigs(oldConfig, req)
	if err != nil {
		return nil, errors.WithMessage(err, "compare data configs")
	}
	if isMatch {
		c.logger.Info(ctx, "no changes in config; skip update")
		return &domain.CreateUpdateConfigResponse{Config: configToDto(*oldConfig, nil), IsChanged: false}, nil
	}

	config := entity.Config{
		Id:      req.Id,
		Name:    req.Name,
		Data:    req.Data,
		Version: req.Version,
		AdminId: adminId,
	}
	updated, err := c.configRepo.UpdateByVersion(ctx, config)
	if err != nil {
		return nil, errors.WithMessage(err, "update config")
	}
	if !updated {
		return nil, entity.ErrConfigConflictUpdate
	}

	err = c.configHistoryService.OnUpdateConfig(ctx, *oldConfig)
	if err != nil {
		return nil, errors.WithMessage(err, "change config history")
	}
	err = c.variableService.SaveVariableLinks(ctx, config.Id, variableExtractionResult.VariableLinks)
	if err != nil {
		return nil, errors.WithMessage(err, "save variable links")
	}

	if oldConfig.Active {
		err = c.emitChangeActiveConfigEvent(ctx, oldConfig.ModuleId)
		if err != nil {
			return nil, errors.WithMessage(err, "emit change active config event")
		}
	}

	newConfig := entity.Config{
		Id:       req.Id,
		Name:     req.Name,
		ModuleId: req.ModuleId,
		Data:     req.Data,
		Version:  req.Version + 1,
		Active:   oldConfig.Active,
	}
	return &domain.CreateUpdateConfigResponse{
		Config: configToDto(newConfig, nil), IsChanged: true}, nil
}

func (c Config) insertNewConfig(ctx context.Context, adminId int, req domain.CreateUpdateConfigRequest) (domain.Config, error) {
	config := entity.Config{
		Id:       uuid.NewString(),
		Name:     req.Name,
		ModuleId: req.ModuleId,
		Data:     req.Data,
		Version:  1,
		Active:   false,
		AdminId:  adminId,
	}

	err := c.moduleService.FilterSecretParams(ctx, req.Data, req.ModuleId)
	if err != nil {
		return domain.Config{}, errors.WithMessage(err, "filter secret params")
	}

	// Check variables before insert so a config with missing variables is never persisted without links.
	extractResult, err := c.extractAndCheckVariables(ctx, config.Id, config.Data)
	if err != nil {
		return domain.Config{}, err
	}
	err = c.configRepo.Insert(ctx, config)
	if err != nil {
		return domain.Config{}, errors.WithMessage(err, "insert new config")
	}
	err = c.variableService.SaveVariableLinks(ctx, config.Id, extractResult.VariableLinks)
	if err != nil {
		return domain.Config{}, errors.WithMessage(err, "save variable links")
	}

	result := configToDto(config, nil)
	return result, nil
}

func (c Config) extractAndCheckVariables(ctx context.Context, configId string, input []byte) (*domain.VariableExtractionResult, error) {
	variableExtractionResult, err := c.variableService.ExtractVariables(ctx, configId, input)
	if err != nil {
		return nil, errors.WithMessage(err, "extract variables")
	}
	if len(variableExtractionResult.AbsentVariables) > 0 {
		details := make(map[string]string)
		for _, variable := range variableExtractionResult.AbsentVariables {
			details[variable] = "variable is not defined"
		}
		return nil, errors.WithMessage(domain.NewConfigValidationError(details), "config validation")
	}
	return variableExtractionResult, nil
}

func (c Config) validateConfigUpdate(ctx context.Context, moduleId string, configData []byte) error {
	schema, err := c.schemaRepo.GetByModuleId(ctx, moduleId)
	if err != nil {
		return errors.WithMessage(err, "get schema by module id")
	}
	if schema == nil {
		return entity.ErrSchemaNotFound
	}

	details, err := validateConfig(configData, schema.Data)
	if err != nil {
		return errors.WithMessage(err, "validate config")
	}
	if len(details) == 0 {
		return nil
	}

	return errors.WithMessage(domain.NewConfigValidationError(details), "config validation")
}

func (c Config) emitChangeActiveConfigEvent(ctx context.Context, moduleId string) error {
	eventPayload := entity.EventPayload{
		ConfigUpdated: &entity.PayloadConfigUpdated{
			ModuleId: moduleId,
		},
	}
	err := c.eventRepo.Insert(ctx, entity.NewEvent(eventPayload))
	if err != nil {
		return errors.WithMessage(err, "insert new event")
	}

	return nil
}

func configToDto(config entity.Config, schema []byte) domain.Config {
	valid := true
	if schema != nil {
		errors, _ := validateConfig(config.Data, schema)
		valid = len(errors) == 0
	}
	return domain.Config{
		Id:        config.Id,
		Name:      config.Name,
		ModuleId:  config.ModuleId,
		Valid:     valid,
		Data:      config.Data,
		Version:   config.Version,
		Active:    bool(config.Active),
		CreatedAt: time.Time(config.CreatedAt),
		UpdatedAt: time.Time(config.UpdatedAt),
	}
}

func validateConfig(config []byte, schema []byte) (map[string]string, error) {
	schemaLoader := gojsonschema.NewBytesLoader(schema)
	configLoader := gojsonschema.NewBytesLoader(config)
	result, err := gojsonschema.Validate(schemaLoader, configLoader)
	if err != nil {
		return nil, errors.WithMessage(err, "validate config")
	}
	details := map[string]string{}
	for _, resultError := range result.Errors() {
		details[resultError.Field()] = resultError.Description()
	}
	return details, nil
}

func isEqualConfigs(oldConfig *entity.Config, reqConfig domain.CreateUpdateConfigRequest) (bool, error) {
	if oldConfig.Name != reqConfig.Name {
		return false, nil
	}

	oldDataMap := make(map[string]any)
	err := json.Unmarshal(oldConfig.Data, &oldDataMap)
	if err != nil {
		return false, errors.WithMessage(err, "unmarshal actual config data")
	}

	reqDataMap := make(map[string]any)
	err = json.Unmarshal(reqConfig.Data, &reqDataMap)
	if err != nil {
		return false, errors.WithMessage(err, "unmarshal request config data")
	}

	return cmp.Equal(oldDataMap, reqDataMap), nil
}
