# Oracle store upgrade

Installing the binary does not activate this change. The `oracle-store` plan
changes consensus state and must run at the same height on all nodes. Retain
the plan for nodes replaying from before that height. Genesis still uses the
original layout for replay; new networks can schedule the plan at height 1.

## Before scheduling

1. Rehearse on a snapshot. Check that the Oracle parameter query returns the
   expected timeout, interval and reward share, and that the dedicated Oracle
   parameter key is empty. Avoid governance updates to either module during
   the transition.
2. Confirm the intended CrossChain `init_module_balance` against genesis and
   governance history. The migration uses the amounts in the checked-in
   mainnet and testnet genesis files, **not** the current bank balance.
   If a different amount was approved, or Oracle parameters were overwritten,
   reconcile the missing settings before scheduling this migration.
3. Coordinate an `[[upgrade]]` entry in `app.toml` with name `oracle-store`
   and the agreed block height. For other chain IDs, set `info` to the same
   positive decimal genesis amount in base units on every node.

## After activation

Check the applied upgrade height and query both parameter sets. Compare the
Oracle settings with the pre-upgrade values. The migration does not mint
coins or reset channel permissions, sequences or pending packages.

If validation fails, the SDK logs the error without recording the upgrade
as applied. Neither parameter set is changed and the legacy routing remains
active. Do not assume an automatic retry: reconcile the source state and
coordinate a new height before proceeding.
