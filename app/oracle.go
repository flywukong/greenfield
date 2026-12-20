package app

import (
	"bytes"
	"context"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	crosschaintypes "github.com/cosmos/cosmos-sdk/x/crosschain/types"
	"github.com/cosmos/cosmos-sdk/x/oracle"
	oraclekeeper "github.com/cosmos/cosmos-sdk/x/oracle/keeper"
	oracletypes "github.com/cosmos/cosmos-sdk/x/oracle/types"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
)

const oracleStoreUpgrade = "oracle-store"

// Keep InitGenesis and pre-upgrade execution identical on replay. Select the
// keeper from the requested state, not a process-wide flag: historical queries
// can run concurrently with execution at a later height.
type oracleModule struct {
	oracle.AppModule
	legacy, current oraclekeeper.Keeper
}

func (m oracleModule) keeper(ctx context.Context) oraclekeeper.Keeper {
	if sdk.UnwrapSDKContext(ctx).IsUpgraded(oracleStoreUpgrade) {
		return m.current
	}
	return m.legacy
}

func (m oracleModule) RegisterServices(cfg module.Configurator) {
	oracletypes.RegisterMsgServer(cfg.MsgServer(), m)
	oracletypes.RegisterQueryServer(cfg.QueryServer(), m)
}

func (m oracleModule) Claim(ctx context.Context, req *oracletypes.MsgClaim) (*oracletypes.MsgClaimResponse, error) {
	return oraclekeeper.NewMsgServerImpl(m.keeper(ctx)).Claim(ctx, req)
}

func (m oracleModule) UpdateParams(ctx context.Context, req *oracletypes.MsgUpdateParams) (*oracletypes.MsgUpdateParamsResponse, error) {
	return oraclekeeper.NewMsgServerImpl(m.keeper(ctx)).UpdateParams(ctx, req)
}

func (m oracleModule) Params(ctx context.Context, req *oracletypes.QueryParamsRequest) (*oracletypes.QueryParamsResponse, error) {
	return m.keeper(ctx).Params(ctx, req)
}

func (m oracleModule) InturnRelayer(ctx context.Context, req *oracletypes.QueryInturnRelayerRequest) (*oracletypes.QueryInturnRelayerResponse, error) {
	return m.keeper(ctx).InturnRelayer(ctx, req)
}

func (app *App) migrateOracleStore(ctx sdk.Context, plan upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
	if ctx.KVStore(app.keys[oracletypes.StoreKey]).Has(oracletypes.ParamsKey) {
		return nil, fmt.Errorf("oracle store is already populated")
	}

	// Oracle ran after CrossChain at genesis. Preserve the latest relayer
	// settings, including governance changes. Never guess missing settings.
	raw := ctx.KVStore(app.keys[crosschaintypes.StoreKey]).Get(oracletypes.ParamsKey)
	var params oracletypes.Params
	if err := app.appCodec.Unmarshal(raw, &params); err != nil {
		return nil, fmt.Errorf("decode legacy oracle params: %w", err)
	}
	// Do not silently discard unknown fields when re-encoding the legacy value.
	if !bytes.Equal(raw, app.appCodec.MustMarshal(&params)) {
		return nil, fmt.Errorf("unexpected legacy oracle params encoding")
	}

	// Restore only the genesis parameter, not the current bank balance.
	// Calling CrossChain.InitGenesis again would mint coins a second time.
	balance := plan.Info // custom chains supply the genesis amount in base units
	switch ctx.ChainID() {
	case upgradetypes.MainnetChainID:
		balance = "35045000000000000000000"
	case upgradetypes.TestnetChainID:
		balance = "1980515000000000000000000"
	}
	amount, ok := sdk.NewIntFromString(balance)
	if !ok || !amount.IsPositive() || amount.String() != balance {
		return nil, fmt.Errorf("invalid crosschain genesis init_module_balance for %s", ctx.ChainID())
	}

	cache, write := ctx.CacheContext()
	if err := app.OracleKeeper.SetParams(cache, params); err != nil {
		return nil, fmt.Errorf("migrate oracle params: %w", err)
	}
	if err := app.CrossChainKeeper.SetParams(cache, crosschaintypes.Params{InitModuleBalance: amount}); err != nil {
		return nil, fmt.Errorf("restore crosschain params: %w", err)
	}
	write()
	return vm, nil
}
