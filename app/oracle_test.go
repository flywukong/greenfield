package app_test

import (
	"encoding/json"
	"os"
	"testing"

	dbm "github.com/cometbft/cometbft-db"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/libs/log"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	crosschaintypes "github.com/cosmos/cosmos-sdk/x/crosschain/types"
	oracletypes "github.com/cosmos/cosmos-sdk/x/oracle/types"
	"github.com/cosmos/cosmos-sdk/x/upgrade"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	"github.com/stretchr/testify/require"

	"github.com/bnb-chain/greenfield/testutil"
)

func TestOracleStoreUpgrade(t *testing.T) {
	for _, network := range []string{"mainnet", "testnet"} {
		t.Run(network, func(t *testing.T) {
			data, err := os.ReadFile("../asset/configs/" + network + "_config/genesis.json")
			require.NoError(t, err)
			var genesis struct {
				ChainID string                     `json:"chain_id"`
				State   map[string]json.RawMessage `json:"app_state"`
			}
			require.NoError(t, json.Unmarshal(data, &genesis))
			app, enc, err := testutil.NewTestApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, genesis.ChainID)
			require.NoError(t, err)
			var cross crosschaintypes.GenesisState
			enc.Marshaler.MustUnmarshalJSON(genesis.State["crosschain"], &cross)
			ctx := app.NewUncachedContext(false, tmproto.Header{ChainID: genesis.ChainID, Height: 2})
			query := app.GRPCQueryRouter().Route("/cosmos.oracle.v1.Query/Params")
			require.NotNil(t, query)
			readOracle := func(ctx sdk.Context) oracletypes.Params {
				t.Helper()
				resp, err := query(ctx, abci.RequestQuery{})
				require.NoError(t, err)
				var result oracletypes.QueryParamsResponse
				enc.Marshaler.MustUnmarshal(resp.Value, &result)
				return result.Params
			}
			update := func(ctx sdk.Context, msg sdk.Msg) {
				t.Helper()
				handler := app.MsgServiceRouter().Handler(msg)
				require.NotNil(t, handler)
				_, err := handler(ctx, msg)
				require.NoError(t, err)
			}

			require.Equal(t, oracletypes.DefaultParams(), readOracle(ctx))
			authority := app.CrossChainKeeper.GetAuthority()
			params := oracletypes.DefaultParams()
			params.RelayerInterval++
			update(ctx, &oracletypes.MsgUpdateParams{Authority: authority, Params: params})
			require.Equal(t, params, readOracle(ctx))
			require.False(t, ctx.KVStore(app.GetKey(oracletypes.StoreKey)).Has(oracletypes.ParamsKey))

			addr := authtypes.NewModuleAddress(crosschaintypes.ModuleName)
			before := app.BankKeeper.GetAllBalances(ctx, addr)
			app.CrossChainKeeper.IncrSendSequence(ctx, 56, 1)
			app.CrossChainKeeper.IncrReceiveSequence(ctx, 56, 1)
			app.CrossChainKeeper.SetChannelSendPermission(ctx, 56, 1, sdk.ChannelAllow)
			// Keep the old snapshot readable while executing the upgrade.
			next, _ := ctx.WithBlockHeight(3).CacheContext()
			plan := upgradetypes.Plan{Name: "oracle-store", Height: 3}
			app.UpgradeKeeper.ApplyUpgrade(next, plan)
			require.True(t, next.IsUpgraded(plan.Name))
			require.Equal(t, params, app.OracleKeeper.GetParams(next))
			require.Equal(t, cross.Params, app.CrossChainKeeper.GetParams(next))
			require.Equal(t, before, app.BankKeeper.GetAllBalances(next, addr))
			require.Equal(t, uint64(1), app.CrossChainKeeper.GetSendSequence(next, 56, 1))
			require.Equal(t, uint64(1), app.CrossChainKeeper.GetReceiveSequence(next, 56, 1))
			require.Equal(t, sdk.ChannelAllow, app.CrossChainKeeper.GetChannelSendPermission(next, 56, 1))

			cross.Params.InitModuleBalance = sdk.NewInt(456)
			update(next, &crosschaintypes.MsgUpdateParams{Authority: authority, Params: cross.Params})
			require.Equal(t, params, readOracle(next))
			changed := params
			changed.RelayerTimeout++
			update(next, &oracletypes.MsgUpdateParams{Authority: authority, Params: changed})
			require.Equal(t, changed, readOracle(next))
			require.Equal(t, cross.Params, app.CrossChainKeeper.GetParams(next))
			require.Equal(t, params, readOracle(ctx))
		})
	}
}

func TestOracleStoreUpgradeSchedule(t *testing.T) {
	const chainID = "greenfield_9000-1"
	app, _, err := testutil.NewTestApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, chainID)
	require.NoError(t, err)
	plan := serverconfig.UpgradeConfig{Name: "oracle-store", Height: 3, Info: "12345"}
	require.NoError(t, app.UpgradeKeeper.RegisterUpgradePlan(chainID, []serverconfig.UpgradeConfig{plan}))
	ctx := app.NewUncachedContext(false, tmproto.Header{ChainID: chainID, Height: 2})
	upgrade.BeginBlocker(app.UpgradeKeeper, ctx, abci.RequestBeginBlock{})
	require.False(t, ctx.IsUpgraded(plan.Name))
	ctx = ctx.WithBlockHeight(3)
	upgrade.BeginBlocker(app.UpgradeKeeper, ctx, abci.RequestBeginBlock{})
	require.True(t, ctx.IsUpgraded(plan.Name))
	require.Equal(t, oracletypes.DefaultParams(), app.OracleKeeper.GetParams(ctx))
	require.Equal(t, sdk.NewInt(12345), app.CrossChainKeeper.GetParams(ctx).InitModuleBalance)
}

func TestOracleStoreUpgradeRejectsUnexpectedState(t *testing.T) {
	const chainID = "greenfield_9000-1"
	app, enc, err := testutil.NewTestApp(log.NewNopLogger(), dbm.NewMemDB(), nil, true, chainID)
	require.NoError(t, err)
	base := app.NewUncachedContext(false, tmproto.Header{ChainID: chainID, Height: 3})
	oracle := oracletypes.DefaultParams()
	cross := crosschaintypes.DefaultParams()
	valid := enc.Marshaler.MustMarshal(&oracle)
	for _, tc := range []struct {
		name           string
		legacy, target []byte
		info           string
	}{
		{"missing", nil, nil, "100"},
		{"malformed", []byte{0xff}, nil, "100"},
		{"unknown field", append(append([]byte{}, valid...), 0x20, 1), nil, "100"},
		{"invalid params", []byte{0x08, 1}, nil, "100"},
		{"crosschain last writer", enc.Marshaler.MustMarshal(&cross), nil, "100"},
		{"occupied target", valid, valid, "100"},
		{"unknown balance", valid, nil, ""},
		{"invalid balance", valid, nil, "-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := base.CacheContext()
			src := ctx.KVStore(app.GetKey(crosschaintypes.StoreKey))
			dst := ctx.KVStore(app.GetKey(oracletypes.StoreKey))
			if tc.legacy == nil {
				src.Delete(crosschaintypes.ParamsKey)
			} else {
				src.Set(crosschaintypes.ParamsKey, tc.legacy)
			}
			if tc.target != nil {
				dst.Set(oracletypes.ParamsKey, tc.target)
			}
			plan := upgradetypes.Plan{Name: "oracle-store", Height: 3, Info: tc.info}
			app.UpgradeKeeper.ApplyUpgrade(ctx, plan)
			require.False(t, ctx.IsUpgraded(plan.Name))
			require.Equal(t, tc.legacy, src.Get(crosschaintypes.ParamsKey))
			require.Equal(t, tc.target, dst.Get(oracletypes.ParamsKey))
		})
	}
}
