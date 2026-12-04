package rds

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/convox/convox/provider/aws/provisioner"
	"github.com/convox/logger"
)

const ProvisionerName = "convox-rds"

type Provisioner struct {
	rdsClient *rds.Client
	ec2Client *ec2.Client
	storage   provisioner.Storage
	logger    *logger.Logger
}

func NewProvisioner(s provisioner.Storage) *Provisioner {
	cfg, err := config.LoadDefaultConfig(context.TODO())
	if err != nil {
		log.Fatal(err)
	}
	return &Provisioner{
		rdsClient: rds.NewFromConfig(cfg),
		ec2Client: ec2.NewFromConfig(cfg),
		storage:   s,
		logger:    logger.New("rds-provisioner"),
	}
}

type ProvisionExtraOpts struct {
	Tags map[string]string
	Meta map[string]string
}

func (p *Provisioner) Provision(id string, options map[string]string, extraOpts ProvisionExtraOpts) error {
	if v, ok := options[ParamImport]; ok {
		pass := options[ParamMasterUserPassword]
		if pass == "" {
			return fmt.Errorf("imported db password is required for import")
		}
		p.logger.Logf("Start db instance import")
		if err := p.Import(id, v, &pass, extraOpts); err != nil {
			return fmt.Errorf("failed to import db instance: %s", err)
		}
		return nil
	}

	_, err := p.storage.GetState(id)
	if err != nil {
		if provisioner.IsNotFoundError(err) {
			if options[ParamSourceDBInstanceIdentifier] != "" {
				p.logger.Logf("Start provision for db replica")
				return p.InstallReplica(id, options, extraOpts)
			}

			if options[ParamDBSnapshotIdentifier] != "" {
				p.logger.Logf("Start provision for db instance from snapshot")
				return p.RestoreFromSnapshot(id, options, extraOpts)
			}

			p.logger.Logf("Start provision for db instance")
			if err := p.Install(id, options, extraOpts); err != nil {
				return fmt.Errorf("failed to install db instance: %s", err)
			}
			return nil
		}
		return err
	}

	p.logger.Logf("Start db instance update")
	if err := p.Update(id, options, extraOpts); err != nil {
		return fmt.Errorf("failed to update db instance: %s", err)
	}
	return nil
}

func (p *Provisioner) Install(id string, options map[string]string, extraOpts ProvisionExtraOpts) error {
	_, err := p.storage.GetState(id)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return err
	} else if err == nil {
		return fmt.Errorf("already found saved state for this id: %s", id)
	}

	options[ParamDBInstanceIdentifier] = provisioner.GenShortResourceName(id)

	if err := p.ApplyInstallDefaults(options); err != nil {
		return err
	}

	installParamsMeta := GetParametersMetaDataForInstall()

	for k := range options {
		if _, has := installParamsMeta[k]; !has {
			return fmt.Errorf("param '%s' is not allowed or supported", k)
		}
	}

	params := []Parameter{}
	for p, m := range installParamsMeta {
		newParam := NewParameter(p, options[p], m)
		if err := newParam.Validate(); err != nil {
			return err
		}

		params = append(params, *newParam)
	}

	for i := range params {
		if err := params[i].Validate(); err != nil {
			return err
		}
	}

	p.logger.Logf("Generating the state data for id: %s", id)
	stateData := NewState(id, StateProvisioning, params)
	stateData.SetMeta(extraOpts.Meta)

	if err := p.createSecurityGroupIfNotProvided(stateData); err != nil {
		return fmt.Errorf("failed to create security group: %s", err)
	}

	if err := p.createDBSubnetGroupIfNotProvided(stateData); err != nil {
		return fmt.Errorf("failed to create subnet group: %s", err)
	}

	createOptions, err := stateData.GenerateCreateDBInstanceInput()
	if err != nil {
		return err
	}

	createOptions.Tags = []rdstypes.Tag{
		{
			Key:   aws.String(ProvisionerName),
			Value: aws.String(stateData.Id),
		},
	}
	createOptions.Tags = append(createOptions.Tags, extraTags(extraOpts.Tags)...)

	p.logger.Logf("Installing db instance: %s", id)
	dbCreateResp, err := p.rdsClient.CreateDBInstance(context.TODO(), createOptions)
	if err != nil {
		p.logger.Errorf("Failed to create db instance: %s", err)
		p.logger.Logf("Uninstalling because of the error: %s", err)
		p.Uninstall(id)
		return err
	}

	if dbCreateResp != nil && dbCreateResp.DBInstance != nil && dbCreateResp.DBInstance.Endpoint != nil &&
		dbCreateResp.DBInstance.Endpoint.Address != nil {
		stateData.Host = *dbCreateResp.DBInstance.Endpoint.Address
	}

	if err := p.SaveState(id, stateData); err != nil {
		p.logger.Logf("Uninstalling because of the error: %s", err)
		p.Uninstall(id)
		return err
	}

	p.logger.Logf("Successfully created db instance, it may take some time to be available")
	p.storage.SendStateLog(id, "successfully created db instance, it may take some time to be available")
	return nil
}

func (p *Provisioner) InstallReplica(id string, options map[string]string, extraOpts ProvisionExtraOpts) error {
	_, err := p.storage.GetState(id)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return err
	} else if err == nil {
		return fmt.Errorf("already found saved state for this id: %s", id)
	}

	var srcDbState *StateData
	if srcDbStateBytes, err := p.storage.GetState(options[ParamSourceDBInstanceIdentifier]); err == nil {
		srcDbState = NewEmptyState()
		if err := srcDbState.LoadState(srcDbStateBytes); err != nil {
			return fmt.Errorf("failed to load source db state: %s", err)
		}
	} else if !provisioner.IsNotFoundError(err) {
		return err
	}

	if options[ParamMasterUserPassword] == "" {
		if srcDbState != nil {
			v, _ := srcDbState.GetParameterValuePtr(ParamMasterUserPassword)
			if v != nil {
				options[ParamMasterUserPassword] = *v
			}
		}
		if options[ParamMasterUserPassword] == "" {
			return fmt.Errorf("source db password is required for read replica, use parameter 'masterUserPassword' to provide it")
		}
	}

	options[ParamDBInstanceIdentifier] = provisioner.GenShortResourceName(id)

	installParamsMeta := GetParametersMetaDataForReadReplicaInstall()

	for k := range options {
		if _, has := installParamsMeta[k]; !has {
			return fmt.Errorf("param '%s' is not allowed or supported", k)
		}
	}

	params := []Parameter{}
	for p, m := range installParamsMeta {
		newParam := NewParameter(p, options[p], m)
		if err := newParam.Validate(); err != nil {
			return err
		}

		params = append(params, *newParam)
	}

	p.logger.Logf("Generating the state data for id: %s", id)
	stateData := NewState(id, StateProvisioning, params)
	stateData.SetMeta(extraOpts.Meta)

	createOptions, err := stateData.GenerateCreateDBInstanceReadReplicaInput()
	if err != nil {
		return err
	}

	if srcDbState != nil {
		if v, err := srcDbState.GetParameterValue(ParamDBInstanceIdentifier); err == nil {
			createOptions.SourceDBInstanceIdentifier = aws.String(v)
		}
		if v, err := srcDbState.GetParameterValue(ParamVPCSecurityGroups); err == nil && len(createOptions.VpcSecurityGroupIds) == 0 {
			createOptions.VpcSecurityGroupIds = provisioner.ConvertToStringArray(v)
		}
	}

	createOptions.Tags = []rdstypes.Tag{
		{
			Key:   aws.String(ProvisionerName),
			Value: aws.String(stateData.Id),
		},
	}
	createOptions.Tags = append(createOptions.Tags, extraTags(extraOpts.Tags)...)

	p.logger.Logf("Installing db instance read replica: %s", id)
	dbCreateResp, err := p.rdsClient.CreateDBInstanceReadReplica(context.TODO(), createOptions)
	if err != nil {
		p.logger.Errorf("Failed to create db instance read replica: %s", err)
		p.logger.Logf("Uninstalling because of the error: %s", err)
		p.Uninstall(id)
		return err
	}

	if dbCreateResp != nil && dbCreateResp.DBInstance != nil && dbCreateResp.DBInstance.Endpoint != nil &&
		dbCreateResp.DBInstance.Endpoint.Address != nil {
		stateData.Host = *dbCreateResp.DBInstance.Endpoint.Address
	}

	if err := p.SaveState(id, stateData); err != nil {
		p.logger.Logf("Uninstalling because of the error: %s", err)
		p.Uninstall(id)
		return err
	}

	p.logger.Logf("Successfully created db instance read replica, it may take some time to be available")
	p.storage.SendStateLog(id, "successfully created db instance read replica, it may take some time to be available")
	return nil
}

func (p *Provisioner) Update(id string, options map[string]string, extraOpts ProvisionExtraOpts) error {
	stateBytes, err := p.storage.GetState(id)
	if err != nil {
		return err
	}

	stateData := NewEmptyState()
	if err := stateData.LoadState(stateBytes); err != nil {
		return err
	}

	if extraOpts.Meta != nil {
		stateData.SetMeta(extraOpts.Meta)
	}

	isPromoted := false
	sourceDBParam := stateData.GetParameter(ParamSourceDBInstanceIdentifier)
	if _, has := options[ParamSourceDBInstanceIdentifier]; !has && sourceDBParam != nil && !sourceDBParam.IsValueEmpty() {
		dbIdentifier, err := stateData.GetParameterValue(ParamDBInstanceIdentifier)
		if err != nil {
			return err
		}

		db, err := p.GetDBInstance(dbIdentifier)
		if err != nil {
			return err
		}

		if aws.ToString(db.ReadReplicaSourceDBInstanceIdentifier) != "" {
			_, err = p.rdsClient.PromoteReadReplica(context.Background(), &rds.PromoteReadReplicaInput{
				DBInstanceIdentifier: &dbIdentifier,
			})
			if err != nil {
				return fmt.Errorf("failed to promote read replica: %s", err)
			}
		}

		stateData.AddOrUpdateParameter(*NewParameterForValuePtr(ParamSourceDBInstanceIdentifier, nil, &MetaData{}))

		if err := p.SaveState(id, stateData); err != nil {
			return err
		}

		p.storage.SendStateLog(id, "promoted the read replica")
		isPromoted = true
	}

	changedParams := []string{}
	for k, v := range options {
		if k == ParamSourceDBInstanceIdentifier && sourceDBParam != nil && sourceDBParam.IsValueEmpty() {
			_ = p.storage.SendStateLog(id, "read replica already promoted, ignoring the source db")
			continue
		}

		changed, err := stateData.UpdateParameterValueForDbUpdate(k, v)
		if err != nil {
			return fmt.Errorf("failed to update parameter value: %s", err)
		}
		if changed {
			changedParams = append(changedParams, k)
		}
	}

	if len(changedParams) == 0 {
		if !isPromoted {
			p.logger.Logf("no changes detected")
			p.storage.SendStateLog(id, "no changes detected")
		}
		return nil
	}

	p.logger.Logf("found changes in these following parameters: %s", strings.Join(changedParams, ", "))

	modifyReqInput, err := stateData.GenerateModifyDBInstanceInput(changedParams)
	if err != nil {
		return fmt.Errorf("failed to generate modification config: %s", err)
	}

	// TODO: Add option manage this from user side
	modifyReqInput.ApplyImmediately = aws.Bool(true)

	p.logger.Logf("Updating db instance: %s", id)

	_, err = p.rdsClient.ModifyDBInstance(context.Background(), modifyReqInput)
	if err != nil {
		return fmt.Errorf("modification request failed with an error: %s", err)
	}

	if err := p.SaveState(id, stateData); err != nil {
		return err
	}

	p.logger.Logf("Successfully applied the db updates")
	p.storage.SendStateLog(id, "successfully applied the db updates")
	return nil
}

func (p *Provisioner) Import(id string, dbIdentifier string, pass *string, extraOpts ProvisionExtraOpts) error {
	_, err := p.storage.GetState(id)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return err
	}

	state := NewStateForImport(id)
	state.SetMeta(extraOpts.Meta)

	p.logger.Logf("Fetching db instance details: %s", dbIdentifier)

	db, err := p.GetDBInstance(dbIdentifier)
	if err != nil {
		return err
	}

	if err := state.ImportState(db, pass); err != nil {
		return err
	}

	if err := p.SaveState(id, state); err != nil {
		return err
	}

	p.logger.Logf("Successfully imported db instance")
	p.storage.SendStateLog(id, "successfully imported db instance")
	return nil
}

func (p *Provisioner) RestoreFromSnapshot(id string, options map[string]string, extraOpts ProvisionExtraOpts) error {
	_, err := p.storage.GetState(id)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return err
	} else if err == nil {
		return fmt.Errorf("already found saved state for this id: %s", id)
	}

	options[ParamDBInstanceIdentifier] = provisioner.GenShortResourceName(id)

	if err := p.ApplyRestoreFromSnapshotDefaults(options); err != nil {
		return err
	}

	installParamsMeta := GetParametersMetaDataForRestoreFromSnapshotInstall()

	for k := range options {
		if _, has := installParamsMeta[k]; !has {
			return fmt.Errorf("param '%s' is not allowed or supported", k)
		}
	}

	params := []Parameter{}
	for p, m := range installParamsMeta {
		newParam := NewParameter(p, options[p], m)
		if err := newParam.Validate(); err != nil {
			return err
		}

		params = append(params, *newParam)
	}

	p.logger.Logf("Generating the state data for id: %s", id)
	stateData := NewState(id, StateProvisioning, params)
	stateData.SetMeta(extraOpts.Meta)

	if err := p.createSecurityGroupIfNotProvided(stateData); err != nil {
		return fmt.Errorf("failed to create security group: %s", err)
	}

	if err := p.createDBSubnetGroupIfNotProvided(stateData); err != nil {
		return fmt.Errorf("failed to create subnet group: %s", err)
	}

	createOptions, err := stateData.GenerateRestoreDBInstanceFromSnapshotInput()
	if err != nil {
		return err
	}

	createOptions.Tags = []rdstypes.Tag{
		{
			Key:   aws.String(ProvisionerName),
			Value: aws.String(stateData.Id),
		},
	}
	createOptions.Tags = append(createOptions.Tags, extraTags(extraOpts.Tags)...)

	p.logger.Logf("Restoring db instance: %s from snapshot", id)
	dbCreateResp, err := p.rdsClient.RestoreDBInstanceFromDBSnapshot(context.TODO(), createOptions)
	if err != nil {
		p.logger.Errorf("Failed to restore db instance from snapshot: %s", err)
		p.logger.Logf("Uninstalling because of the error: %s", err)
		p.Uninstall(id)
		return err
	}

	if dbCreateResp != nil && dbCreateResp.DBInstance != nil && dbCreateResp.DBInstance.Endpoint != nil &&
		dbCreateResp.DBInstance.Endpoint.Address != nil {
		stateData.Host = *dbCreateResp.DBInstance.Endpoint.Address
	}

	if err := p.SaveState(id, stateData); err != nil {
		p.logger.Logf("Uninstalling because of the error: %s", err)
		p.Uninstall(id)
		return err
	}

	p.logger.Logf("Successfully restored db instance from snapshot, it may take some times to be available")
	p.storage.SendStateLog(id, "successfully restored db instance from snapshot")
	return nil
}

func (p *Provisioner) Uninstall(id string) error {
	p.logger.Logf("Fetching the state data for id: %s", id)
	stateBytes, err := p.storage.GetState(id)
	if err != nil {
		return err
	}

	p.logger.Logf("Loading the state data for id: %s", id)
	state := NewEmptyState()
	if err := state.LoadState(stateBytes); err != nil {
		return err
	}

	deletionProtectionEnabled, err := p.deleteDBInstancesIfManaged(state)
	if err != nil {
		return err
	}

	if deletionProtectionEnabled {
		return nil
	}

	if err := errors.Join(p.deleteSecurityGroupIfManaged(state), p.deleteDBSubnetGroupIfManaged(state)); err != nil {
		return err
	}

	p.logger.Logf("Uninstalled the db resources for id: %s", id)

	return nil
}

func (p *Provisioner) SaveState(id string, stateData *StateData) error {
	p.logger.Logf("Saving the state data for id: %s", id)
	stateBytes, err := stateData.GetStateInBytes()
	if err != nil {
		p.logger.Errorf("Failed to get state bytes: %s", err)
		return err
	}

	if err := p.storage.SaveState(id, stateBytes, ProvisionerName, stateData.Meta); err != nil {
		p.logger.Errorf("Failed to save state: %s", err)
		return err
	}
	return nil
}

func (p *Provisioner) WaitUntilDBIsAvailable(id string) error {
	stateBytes, err := p.storage.GetState(id)
	if err != nil {
		return err
	}

	stateData := NewEmptyState()
	if err := stateData.LoadState(stateBytes); err != nil {
		return err
	}

	dbIdentifier, err := stateData.GetParameterValue(ParamDBInstanceIdentifier)
	if err != nil {
		return err
	}

	p.logger.Logf("Waiting for db instance to be available")
	if err := p.waitUntilTargetDBIsAvailableAfterInstall(dbIdentifier); err != nil {
		return err
	}
	p.logger.Logf("Db instance is now available")
	return nil
}

func (p *Provisioner) IsDbAvailable(id string) (bool, error) {
	stateBytes, err := p.storage.GetState(id)
	if err != nil {
		return false, err
	}

	stateData := NewEmptyState()
	if err := stateData.LoadState(stateBytes); err != nil {
		return false, err
	}

	dbIdentifier, err := stateData.GetParameterValue(ParamDBInstanceIdentifier)
	if err != nil {
		return false, err
	}

	status, err := p.getDbStatus(dbIdentifier)
	if err != nil {
		return false, err
	}

	return provisioner.TargetExistsInStringArray(DbInstanceAvailableStates, status), nil
}

func (p *Provisioner) GetDbStatus(id string) (string, error) {
	stateBytes, err := p.storage.GetState(id)
	if err != nil {
		return "", err
	}

	stateData := NewEmptyState()
	if err := stateData.LoadState(stateBytes); err != nil {
		return "", err
	}

	dbIdentifier, err := stateData.GetParameterValue(ParamDBInstanceIdentifier)
	if err != nil {
		return "", err
	}

	return p.getDbStatus(dbIdentifier)
}

func (p *Provisioner) GetConnectionInfo(id string) (*provisioner.ConnectionInfo, error) {
	p.logger.Logf("Fetching the state data for id: %s", id)
	stateBytes, err := p.storage.GetState(id)
	if err != nil {
		return nil, err
	}

	p.logger.Logf("Loading the state data for id: %s", id)
	state := NewEmptyState()
	if err := state.LoadState(stateBytes); err != nil {
		return nil, err
	}

	var (
		user   string
		pass   string
		dbName string
		port   string
	)

	usernamePtr := state.GetParameter(ParamMasterUsername)
	if usernamePtr != nil && !usernamePtr.IsValueEmpty() {
		user = *usernamePtr.Value
	}

	passPtr := state.GetParameter(ParamMasterUserPassword)
	if passPtr != nil && !passPtr.IsValueEmpty() {
		pass = *passPtr.Value
	}

	portPtr := state.GetParameter(ParamPort)
	if portPtr != nil && !portPtr.IsValueEmpty() {
		port = *portPtr.Value
	}

	dbNamePtr := state.GetParameter(ParamDBName)
	if dbNamePtr != nil && !dbNamePtr.IsValueEmpty() {
		dbName = *dbNamePtr.Value
	}

	fill := state.Host == "" || usernamePtr == nil || portPtr == nil || dbNamePtr == nil
	if fill {
		if err := p.WaitUntilDBIsAvailable(id); err != nil {
			return nil, err
		}
	}

	dbIdentifier, err := state.GetParameterValue(ParamDBInstanceIdentifier)
	if err != nil {
		return nil, err
	}

	dbResp, err := p.GetDBInstance(dbIdentifier)
	if err != nil {
		return nil, err
	}

	if fill {
		if dbResp.Endpoint == nil || dbResp.Endpoint.Address == nil {
			return nil, fmt.Errorf("db enpoint not found")
		}

		state.Host = *dbResp.Endpoint.Address

		if dbResp.Endpoint == nil || dbResp.Endpoint.Port == nil {
			return nil, fmt.Errorf("db enpoint port not found")
		}
		port = strconv.FormatInt(int64(*dbResp.Endpoint.Port), 10)

		if dbResp.MasterUsername == nil {
			return nil, fmt.Errorf("db master username not found")
		}
		user = *dbResp.MasterUsername

		dbName = provisioner.GetValueFromStringPtr(dbResp.DBName, "")

		state.AddOrUpdateParameter(*NewParameter(ParamDBName, dbName, &MetaData{}))
		state.AddOrUpdateParameter(*NewParameter(ParamMasterUsername, user, &MetaData{}))
		state.AddOrUpdateParameter(*NewParameter(ParamPort, port, &MetaData{}))

		if err := p.SaveState(id, state); err != nil {
			return nil, err
		}
	}

	return &provisioner.ConnectionInfo{
		Host:       state.Host,
		Port:       port,
		UserName:   user,
		Password:   pass,
		Database:   dbName,
		RequireTLS: requiresTLS(dbResp),
	}, nil
}

// rds.force_ssl is on in the default parameter groups from PostgreSQL 15; a custom group may turn it off.
func requiresTLS(db *rdstypes.DBInstance) bool {
	if aws.ToString(db.Engine) != "postgres" || len(db.DBParameterGroups) == 0 || !strings.HasPrefix(aws.ToString(db.DBParameterGroups[0].DBParameterGroupName), "default.") {
		return false
	}

	major, err := strconv.Atoi(strings.Split(aws.ToString(db.EngineVersion), ".")[0])
	return err == nil && major >= 15
}

func (p *Provisioner) createSecurityGroupIfNotProvided(state *StateData) error {
	securityGroups, err := state.GetParameterValue(ParamVPCSecurityGroups)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return err
	}
	if securityGroups != "" {
		p.logger.Logf("vpc security group id is provided, using it")
		return nil
	}

	// check if we already have managed sg, incase of create failure of the db
	p.logger.Logf("checking if vpc security group id is already created")
	sgList, err := p.GetSecurityGroupByTags(map[string]string{
		ProvisionerName: state.Id,
	})
	if err != nil {
		return err
	}

	if len(sgList) > 0 {
		p.logger.Logf("found vpc security group id: %s", *sgList[0].GroupId)
		return state.InitializeParameterValue(ParamVPCSecurityGroups, *sgList[0].GroupId)
	}

	// otherwise create one
	p.logger.Logf("creating vpc security group id")
	vpcID, err := state.GetParameterValue(ParamVPC)
	if err != nil {
		return err
	}

	vpcCidr, err := p.GetVPCCIDR(vpcID)
	if err != nil {
		return err
	}

	port, err := state.GetParameterValueInt32Ptr(ParamPort)
	if err != nil {
		return err
	}
	if port == nil {
		return fmt.Errorf("port parameter is not defined")
	}

	groupID, err := p.CreateSecurityGroup(fmt.Sprintf("db-sg-%s", state.Id), vpcID, state.Id)
	if err != nil {
		return fmt.Errorf("failed to create db security group: %s", err)
	}

	if err := p.AddIngressRule(groupID, *port, vpcCidr); err != nil {
		p.DeleteSecurityGroup(groupID)
		return err
	}

	if err := state.InitializeParameterValue(ParamVPCSecurityGroups, groupID); err != nil {
		p.DeleteSecurityGroup(groupID)
		return err
	}

	return nil
}

func (p *Provisioner) createDBSubnetGroupIfNotProvided(state *StateData) error {
	subnetGroupName, err := state.GetParameterValue(ParamDBSubnetGroupName)
	if err != nil && !provisioner.IsNotFoundError(err) {
		return err
	}
	if subnetGroupName != "" {
		p.logger.Logf("db subnet group id is provided, using it")
		return nil
	}

	p.logger.Logf("checking if db subnet group is already created")
	subnetGroupName = dbSubnetGroupName(state.Id)
	dbSbg, err := p.GetDBSubnetGroup(*&subnetGroupName)
	if dbSbg != nil {
		if err := state.InitializeParameterValue(ParamDBSubnetGroupName, subnetGroupName); err != nil {
			return err
		}
		return nil
	}

	p.logger.Logf("creating db subnet group")

	subnetIdsStr, err := state.GetParameterValue(ParamSubnetIds)
	if err != nil {
		return err
	}
	groupName, err := p.CreateDBSubnetGroup(subnetGroupName, provisioner.ConvertToStringArray(subnetIdsStr), state.Id)
	if err != nil {
		return fmt.Errorf("failed to create db subnet group: %s", err)
	}

	if err := state.InitializeParameterValue(ParamDBSubnetGroupName, groupName); err != nil {
		p.DeleteDBSubnetGroup(subnetGroupName)
		return err
	}

	return nil
}

func (p *Provisioner) GetDBInstance(dbIdentifier string) (*rdstypes.DBInstance, error) {
	input := &rds.DescribeDBInstancesInput{
		DBInstanceIdentifier: aws.String(dbIdentifier),
	}

	result, err := p.rdsClient.DescribeDBInstances(context.Background(), input)
	if err != nil {
		var nf *rdstypes.DBInstanceNotFoundFault
		if errors.As(err, &nf) {
			return nil, fmt.Errorf("db instance not found")
		}
		return nil, fmt.Errorf("failed to describe db instances: %s", err)
	}

	if len(result.DBInstances) == 0 {
		return nil, fmt.Errorf("db instance not found")
	}

	return &result.DBInstances[0], nil
}

func (p *Provisioner) DeleteDBInstance(dbIdentifier string) error {
	input := &rds.DeleteDBInstanceInput{
		DBInstanceIdentifier: aws.String(dbIdentifier),
	}

	resp, err := p.GetDBInstance(dbIdentifier)
	if err != nil {
		return err
	}

	if resp.ReadReplicaSourceDBInstanceIdentifier != nil && *resp.ReadReplicaSourceDBInstanceIdentifier != "" {
		input.SkipFinalSnapshot = aws.Bool(true)
	} else {
		input.FinalDBSnapshotIdentifier = aws.String(fmt.Sprintf("%s-final-snapshot-%d", dbIdentifier, time.Now().UTC().Unix()))
	}

	_, err = p.rdsClient.DeleteDBInstance(context.Background(), input)
	if err != nil {
		return fmt.Errorf("failed to delete db instance: %s", err)
	}

	return nil
}

// this will delete db if managed and deletion protection is disbaled
func (p *Provisioner) deleteDBInstancesIfManaged(state *StateData) (bool, error) {
	dbIdentifier, err := state.GetParameterValue(ParamDBInstanceIdentifier)
	if err != nil {
		return false, err
	}

	resp, err := p.GetDBInstance(dbIdentifier)
	if err != nil {
		if IsNotFoundError(err) {
			return false, nil
		}
		return false, err
	}

	if resp.DeletionProtection != nil && *resp.DeletionProtection {
		return true, nil
	}

	if status := aws.ToString(resp.DBInstanceStatus); status == "deleting" || status == "delete-precheck" {
		p.logger.Logf("Waiting for db instance %s to finish deleting", dbIdentifier)
		return false, fmt.Errorf("db instance %s: %w", dbIdentifier, provisioner.ErrDeleteInProgress)
	}

	for _, v := range resp.TagList {
		if v.Key != nil && *v.Key == ProvisionerName && v.Value != nil && *v.Value == state.Id {
			p.logger.Logf("Deleting db instance: %s", dbIdentifier)
			if err := p.DeleteDBInstance(dbIdentifier); err != nil {
				return false, err
			}
			return false, fmt.Errorf("db instance %s: %w", dbIdentifier, provisioner.ErrDeleteInProgress)
		}
	}
	return false, nil
}

func (p *Provisioner) deleteSecurityGroupIfManaged(state *StateData) error {
	sgList, err := p.GetSecurityGroupByTags(map[string]string{
		ProvisionerName: state.Id,
	})
	if err != nil {
		return err
	}

	var errs []error
	for i := range sgList {
		groupId := *sgList[i].GroupId
		p.logger.Logf("Deleting db security group: %s", groupId)
		if err := p.DeleteSecurityGroup(groupId); err != nil {
			errs = append(errs, fmt.Errorf("%w %s: %w", provisioner.ErrGroupDelete, groupId, err))
		}
	}
	return errors.Join(errs...)
}

func (p *Provisioner) deleteDBSubnetGroupIfManaged(state *StateData) error {
	name := dbSubnetGroupName(state.Id)
	if v, _ := state.GetParameterValue(ParamDBSubnetGroupName); v != name {
		return nil
	}

	p.logger.Logf("Deleting db subnet group: %s", name)
	var nf *rdstypes.DBSubnetGroupNotFoundFault
	if err := p.DeleteDBSubnetGroup(name); err != nil && !errors.As(err, &nf) {
		return fmt.Errorf("%w %s: %w", provisioner.ErrGroupDelete, name, err)
	}
	return nil
}

func dbSubnetGroupName(id string) string {
	return fmt.Sprintf("db-subg-%s", id)
}

func extraTags(tags map[string]string) []rdstypes.Tag {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]rdstypes.Tag, 0, len(keys))
	for _, k := range keys {
		out = append(out, rdstypes.Tag{
			Key:   aws.String(k),
			Value: aws.String(tags[k]),
		})
	}
	return out
}
