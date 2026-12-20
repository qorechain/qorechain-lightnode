# QoreChain Light Node

**v3.1.16** - **Post-quantum keys:** key generation, registration and rotation refuse a key the chain refuses under its key structure rule (per polynomial, enough coefficients in the expected ranges, and no trivial forgery), so the node never makes or sends such a key. A refused key message says whether a fee was spent: nothing when it was refused before reaching a block, the fee when it failed inside one. A key that another account already holds is explained as such, with how to make a new one; keys the node derives for a registration or rotation are bound to the account, so two accounts never get the same key from the same words. `tools/release-sign` can also sign the chain release manifests, with their own key. **First heartbeat at once:** `register` sends the first heartbeat right after the registration, `start` checks for one as soon as the first header is synced instead of a check interval later, and a node registered again under a running daemon tries at once instead of waiting out its old interval. If the chain says that heartbeat is not due yet, the registration stands and the node sends it when it is. **Heartbeats on time:** the node waits for the exact height at which the chain accepts the next heartbeat, instead of looking once a minute. Each heartbeat used to go out about 28 blocks late, which the chain counts as lost uptime (close to 3% over time); it now goes out within a few blocks. It is still never sent early. After a failure that cost nothing, such as an endpoint that did not answer, it tries again after 10 seconds and then in growing steps, so a short outage does not use up the grace period the chain allows. The interval is read from the chain every few minutes, so a governance change applies without a restart or an edit of `interval_blocks`. `status` shows the uptime the chain judges rewards on next to the minimum, and says when the current registration has sent no heartbeat yet and from which height the chain accepts it. The dashboard shows the same uptime, or "pending first heartbeat" right after registering again, while the chain still counts the earlier registration's last heartbeat. **The SX Docker image no longer carries `qorechaind`** or its native libraries: the node has signed natively since 3.1.8, so the image is the light node alone, and the compose file no longer mounts a qorechaind keyring. An operator whose account key still lives only in a qorechaind keyring moves it with `keys add-operator --recover` once, or runs `register --print` on a host that has qorechaind.

**v3.1.15** - **config file is private.** `config.toml` holds the dashboard token; it is now written owner-only (0600), an existing file left 0644 by an earlier release is tightened when the node starts or saves it, and `onboard` creates the config folder 0700. **Heartbeat pacing does not depend on the endpoint alone:** a `last_heartbeat` the node cannot read (or one above the synced height) stops the heartbeat instead of being read as 0; `interval_blocks` has a floor of 100 blocks and `check_interval` of 10s; the node remembers the height of its own last heartbeat, backs off after failed submissions (doubling from the check interval, at most 10 minutes), and with the built-in signer simulates each heartbeat and claim before broadcasting, so a transaction the chain would refuse costs no fee. **Header sync:** the chain tip is the lowest height reported by the answering sources, and with witnesses configured a header is stored only when at least one witness answers, so the primary endpoint alone can no longer move the node to a height nobody else serves. **Post-quantum keys:** the account's words are read in their one canonical spelling (any case, spacing or Unicode form gives the same account, and a word with a wrong checksum is refused). An account whose key a wallet registered from the words exactly as typed is detected and moved to the canonical key with one rotation (`keys add-operator --recover` does it, `keys rotate-pqc` does it later); an account that already has this node's key is never asked to register again, and the same key registered meanwhile counts as success. Key messages are simulated first, with the gas limit taken from the simulation, so a refused proof of possession, a refused key or a short gas limit costs no fee, and the refusal says what to do.

**v3.1.14** - **security fixes (reports QSR-2026-0830, 0831, 0832, 0835, 0836).** `keys import <name>` reads the hex key from standard input or `--key-file`; a key given on the command line (visible in the process list and shell history) is refused unless `--unsafe-argv`. The keystore is written atomically (temporary file, fsync, rename), keeps the previous generation as `keys.enc.bak`, and takes a lock across processes, so two commands at once no longer lose a key and a crash no longer truncates `keys.enc`. Every chain REST response is capped at 4 MiB and error messages keep only the first 512 bytes; the node warns when its REST endpoint is plain http to another machine. The dashboard WebSocket takes at most 32 connections and 4 KB messages, and drops a connection that stays silent (the dashboard page answers each ping). Auto-claim checks at most every 10 minutes and submits at most one claim every 6 hours, so an endpoint reporting rewards the node does not have can cost at most a few claim fees a day.

**v3.1.13** - **testnet nodes find the REST API on their own.** With `api_addr` empty (what `onboard` writes) the node derives the REST address from `rpc_addr`; it handled `rpc.qore.host` -> `api.qore.host` but not `rpc-testnet.qore.host` -> `api-testnet.qore.host`, so a testnet node set up from the docs sent every REST query (licence, registration, status) to the RPC host and got "404 page not found". `keys add-operator` now says where the licence comes from on each network instead of "buy the licence" (free on testnet). `onboard` writes the derived `api_addr` into `config.toml`. **Lower heartbeat fees:** the fee is charged on the gas limit, not on the gas used, and the node declared 300,000 for ~165,000-172,000 used; it now declares what the last run of that transaction used plus a quarter (the configured `gas` stays the ceiling, and an out-of-gas refusal goes back to it), about 25-30% less per heartbeat. **Fee balance warning:** after each heartbeat, and when the chain refuses one for insufficient funds, the node warns when the operator account's spendable balance covers fewer than 3 days of heartbeats (it showed the mainnet test node at 0 heartbeats left; on mainnet heartbeats cost about 1.4-2 QOR a day).

**v3.1.12** - **reputation warnings work.** The node reads each delegated validator's score from `/qorechain/reputation/v1/validator/<valoper>` (served on testnet since chain v3.2.6-b2; mainnet from the release after v3.2.5) and warns when it is below `min_reputation`. A validator the chain has not scored yet (404) is skipped quietly. The first release a 3.1.11 node installs by itself.

**v3.1.11** - **the node updates itself.** Every 6 hours it checks the release channel of its network; a new version is announced in the log, on the UX dashboard and at `/api/update`, and with `[update] mode = "auto"` (the default) installed and restarted into. It installs only a release whose checksums carry the QoreChain release signature (Ed25519, public key built into the binary), whose binary matches its signed checksum and which runs and reports the expected version; the previous binary stays next to it as `<name>.old`. In a container, or where the binary's folder is not writable, it only announces. `lightnode-sx update` (or `update --check`) does the same on demand. **Delegation alerts that work:** the node now warns when a validator you delegate to is jailed or leaves the active set, and when your bonded stake falls below the light node minimum, the two cases where the chain silently stops paying. The validator reputation warning reads `/qorechain/reputation/v1/validator/<valoper>`; until a network serves it the node says so once and asks again every 6 hours, so the warning starts on its own when scores are published. **Testnet licence message** points to the self-service request on the dashboard (Tools -> Light Node, testnet selected), granted within minutes. 3.1.10 and earlier do not update themselves: install 3.1.11 by hand once.

**v3.1.10** - **`register` counts stake the way the chain does.** The chain counts only stake bonded to validators that are bonded now; `register` also counted delegations to jailed or unbonded validators, so it could pass its own check and then be refused on chain. **Licence messages follow the network:** on mainnet they point to the dashboard's Tools -> Light Node tab; on testnet, where licences are free and the dashboard sells nothing, to a free grant on request. Texts that still sent operators to create the account with qorechaind or to edit `operator_address` by hand now point to `keys add-operator`; the UX banner names `lightnode-ux`; the compose file defaults to the public RPC and marks the qorechaind mount as fallback only; the build is CGO-free and the UX port is 8420, as the docs now say. Found by the dashboard session while rewriting the public light node docs.

**v3.1.9** - **an account whose wallet already registered a post-quantum key can run a node.** The chain accepts only the key on the account, and most accounts set up in a wallet have one, derived from the same words; 3.1.8 then refused to register. `keys add-operator --recover` now derives that key from the words, exactly as qorechaind `tx pqc recover-key` does (the wallet-adapter derivation, and the dashboard's older one), and the node signs with it. An account with no key gets one derived from its words, so the words restore the node's key too; a key the words cannot reproduce is refused up front, with the advice to use a dedicated account. Verified on the v3.2.3 devnet: a key registered by qorechaind from the words, then recovery, delegation, registration and heartbeat from the node.

**v3.1.8** - **the node signs its own transactions, on every platform.** Until now every on-chain step went through the `qorechaind` CLI, which is published for linux/amd64 only, so on macOS, Windows and Linux arm64 a node could run but never register, heartbeat or claim. The hybrid post-quantum transaction (ML-DSA-87 over the body without the PQC extension, secp256k1 over the body with it) is now built in pure Go, from the chain's own contract, and verified on a v3.2.3 devnet with classical fallback disabled, as mainnet runs: key registration with proof of possession, delegation, registration, heartbeat and claim, from macOS arm64 and from Linux arm64 and amd64 containers, with no `qorechaind` installed. `keys add-operator` stores the operator account key (new, or `--recover` from the account's words, derived exactly as qorechaind and Keplr do), and `register` then does every step itself: attaches the node key as the account's post-quantum key, delegates the missing stake with `--delegate-to`, registers. The sign-bytes version is read from the network over every plan name that switched it, and the proof of possession is sent only where the chain knows the field. `qorechaind` remains the fallback for nodes whose operator key lives in a qorechaind keyring (`register --print`). Also in this release, the 3.1.7 fixes below, which were never published on their own.

**v3.1.7** (not published separately) - the release that makes registration work end to end, found by running the whole path on a v3.2.3 devnet: licence, post-quantum key, stake, register, heartbeat, claim. **Heartbeats and claims could not reach the public RPC:** the signer rewrote `https://rpc.qore.host` to `tcp://rpc.qore.host`, which `qorechaind` refuses, so a node pointed at it would have failed every heartbeat and been marked inactive within the hour. Nobody hit this only because no node was registered yet. **A transaction is now reported only once it is in a block**, with the block's verdict: a sync broadcast's code 0 means the mempool took it, and on the devnet a registration passed that check and then failed in the block. **The heartbeat and the claim no longer race:** they sign from one account, and built in the same minute the second was refused for a stale sequence (code 32). **`onboard` produced a node that could not register:** it saved the key without its public key, so `register` printed an empty `register-key-v2`; it named the key `validator` while `config.toml` said `operator`; it left `chain_id` on the testnet whatever endpoint was given; and without `QORE_LIGHTNODE_KEYRING_PASSPHRASE` it generated a key and then lost it. Keys saved by earlier versions are repaired when read. **`register` prints commands that run as printed:** each carries `--node`, the key is exported with `keys export --out` (a redirected export ended in a newline that `qorechaind` rejects), and it says when the operator account is below the chain's 1,000 QOR minimum stake instead of letting the registration fail. **The UX build has `onboard`, `keys` and `register`:** it told a new user to run `lightnode-ux onboard`, a command it did not have. Signing still needs `qorechaind`, which is published for linux/amd64 only (bundled in the SX Docker image); on macOS, Windows and Linux arm64 the node runs and verifies but cannot register yet.

**v3.1.6** - fixes found by pairing QoreX with a real 3.1.5 node. **Staking rewards and delegations were read for the wrong account:** the node used its keyring key's address, which for a post-quantum key is not a chain account, so `/api/rewards` had no `staking_rewards` and `/api/delegation` was empty for an operator holding real stake; both now use `operator_address`. **The delegation table was empty in every release:** the API sent `Validator`/`Amount`, while the node's own web dashboard and QoreX read `validator`/`amount`. Delegations are also synced at start instead of five minutes later, ordered by amount instead of as text, and `staking_rewards` is reported in whole uqor. **The SX node can serve the dashboard API** (`[dashboard] enabled = true`, same token and exposure rules as UX), so QoreX can pair with the nodes that register and earn. `config.example.toml` had `log_level`/`log_format` under `[dashboard]`, where they were ignored; they are top-level now. No migration.

**v3.1.5** - compatible with the chain through v3.2.3, and three fixes that change what an operator sees. **A registered node was reported as unregistered:** the client decoded the light-node queries from shapes the chain never sends (it answers `{"node":...,"found":...}`, not `{"light_node":...}`), so `status` said "not registered" and `auto_claim` never found anything to claim. **`/api/rewards` reported the staking yield** under the field QoreX shows as light-node earnings; `total_rewards` is now the light-node accrual and `staking_rewards` carries the staking figure, along with `heartbeat_age_blocks`, `auto_claim` and `last_claimed_at`, which QoreX expected and never received. **The dashboard ignored the access token** QoreX sends: set `[dashboard] token` and every `/api` route and `/ws` require it (nothing changes if you leave it empty). Also: plaintext witnesses must be real loopback addresses, not names that merely start with `127.` (QSR-2026-0020); an expired licence is reported as expired rather than suspended; and the new `/api/rewardpool` shows what is earnable, with the per-node bound as a monthly figure and which bound the chain is applying (the monthly one from chain v3.2.3). An Android build that verifies the chain, but does not register or earn, is in `android/`. No config, key or data migration: `git pull && docker compose up -d --build lightnode-sx`.

**v3.1.4** - the SX image's bundled signer moves to `qorechaind` v3.2.0, the release mainnet runs since height 2,981,742 (25 September 2026). From that height the chain verifies only the v2 hybrid sign-bytes, and the v3.1.95 signer that 3.1.3 shipped still signed v1, so every heartbeat and reward claim from a 3.1.3 container is refused with code 21 (`pqc`). The v3.2.0 `tx pqc cosign` asks the node which form the network expects (`--sign-bytes auto`, its default), so the same image signs correctly on mainnet and on testnet. Nothing else changes: keys, config and data volumes carry over. The compose file builds the image from this repository, so update with `git pull && docker compose up -d --build lightnode-sx`; a plain `docker compose up` or `restart` reuses the old image and keeps the old signer. If you run `lightnode-sx` outside Docker with your own `qorechaind`, upgrade that binary to v3.2.0 from https://download.qore.host/mainnet/latest.json.

**v3.1.3** — the release that lets an SX node actually live on chain. Registration is licence-gated by the tool as well as by the chain: `register` and `status` ask the chain for the `lightnode_operator` licence on `operator_address` and, without one, say so and where it is bought (dashboard, Tools -> Buy License) instead of printing commands the chain would refuse. Heartbeats are on by default and paced by the chain's own `last_heartbeat`; the daemon drives the `qorechaind` signer (generate, then post-quantum cosign), which the SX Docker image now bundles from the release channel with a pinned digest, so a container node stays active without a second install. The "auto-compound" loop, which signed a document the chain could never verify and logged a failure every hour, is replaced by an opt-in `auto_claim` of light-node rewards through the same signer; nothing re-delegates from the server. Both keyrings can sign with the key they hold (it was a stub). Also: the operator wallet explained by the tool (`keys list`/`create`/`show`, `operator_address` validated), `api_addr`, and `QORECHAIN_RPC_ADDR` finally honoured.

**v3.1.1** — aligned with `qorechain-core@v3.0.2`. Adds a PQC regression test suite (keygen, sign, verify, and tamper-detection) that guards the v3.0.2 signature-verification fix, and runs it in CI. No runtime behaviour change from v3.1.0.

Light node client for the QoreChain network. Provides two editions:

- **SX (Server eXperience)** — headless daemon with CLI for server deployments
- **UX (User eXperience)** — embedded web dashboard with CLI for desktop use

## Features

- Header verification via skipping verification light client
- Delegated staking with multi-validator split
- Auto-compound rewards with configurable intervals
- Reputation-aware validator rebalancing
- Real-time network telemetry (validators, consensus, bridge, tokenomics)
- On-chain registration with heartbeat liveness proofs
- 3% block reward eligibility for active light nodes
- Post-quantum cryptography support (Dilithium-5)
- **Interactive onboarding wizard** that runs a PQC self-test, accepts the chain RPC endpoint, and imports or generates a Dilithium-5 validator key
- **Local-only mode** so the node can prove its PQC stack works even before the chain itself is deployed
- **Live PQC self-test** — `lightnode-sx selftest` runs keygen -> sign -> verify -> tamper-detection in under a second

## Quick Start

### First-time setup

Registering a node needs a `lightnode_operator` licence on the operator account (bought on the dashboard, granted on chain), at least 1,000 QOR delegated from that account to any bonded validator, and a few QOR for fees. Nothing else needs installing: the node signs its own transactions on Linux, macOS and Windows.

```bash
# 1. The keys are stored encrypted; keep this set for every command below
export QORE_LIGHTNODE_KEYRING_PASSPHRASE='choose-a-passphrase'

# 2. Self-test, endpoint (mainnet: https://rpc.qore.host), node key
lightnode-sx onboard

# 3. The operator account: the one the licence is for (--recover reads its
#    words from standard input), or a new one (its 24 words are shown once)
lightnode-sx keys add-operator --recover

# 4. Attaches the node key as the account's post-quantum key, delegates the
#    missing stake if you name a validator, registers. Each step is confirmed
#    in a block before the next. The first heartbeat goes out right after.
lightnode-sx register --delegate-to qorvaloper1...

# 5. Keep it running: heartbeats follow on their own, at the interval the chain sets
lightnode-sx start
lightnode-sx status
```

**Rewards begin with the first heartbeat.** A registered node that has never sent one earns nothing. After that the reward follows the node's uptime, the heartbeats sent against those expected, so keep it running.

**Uptime is counted over the last 14 days**, by the time in the block headers, so the window is 14 days however fast blocks come. Below the chain's minimum (80%) the node earns nothing; above it, a higher uptime is a larger share. An outage is forgotten 14 days later, and a node back from a long one earns again after about 11 days of regular heartbeats. Registering again does not clear the record: the window stops while the node is deregistered and goes on from the same place afterwards. The interval since the last heartbeat also still applies, and nothing is earned until the new registration has sent its first one. The rule applies from chain v3.3.0 (mainnet from height 4,881,500); before it, uptime was counted over the whole registration.

`status` shows the last heartbeat and the uptime next to the minimum, or that this registration has sent no heartbeat yet and from which height the chain accepts it.

`register` checks the licence first and says where to get one if it is missing. The UX build (`lightnode-ux`) has the same commands and shares the same home directory. An operator whose account key stays in a qorechaind keyring can skip step 3 and run `register --print` for the equivalent qorechaind commands.

The wizard asks for:
- **Chain RPC endpoint** - the chain id is read from it. Leave it blank to run in local-only mode.
- **Private key** - paste a hex-encoded Dilithium-5 key, or type `g` to generate a fresh one on this node.

### Build from Source

```bash
# SX edition (server daemon)
CGO_ENABLED=0 go build -o build/lightnode-sx ./cmd/lightnode-sx/

# UX edition (dashboard + daemon)
CGO_ENABLED=0 go build -o build/lightnode-ux ./cmd/lightnode-ux/
```

### Docker

```bash
docker compose up lightnode-sx    # server edition
docker compose up lightnode-ux    # dashboard edition (port 8420)
```

### Updates

A running node follows its network's releases on its own (`[update] mode` in `config.toml`: `auto`, `notify` or `off`). To check or update by hand:

```bash
lightnode-sx update --check   # is there a newer release?
lightnode-sx update           # verify, install, keep the old binary as .old; then restart the service
```

Docker nodes are told about a new release but do not modify the image: pull the new one and recreate the container.

### Verify the PQC stack any time

```bash
lightnode-sx selftest
```

Runs 5 checks: keygen, sign, verify-valid, reject-tampered-sig, reject-tampered-msg.

## Additional Documentation

- [Installation Guide](./INSTALLATION_GUIDE.md)
- [FAQ](./FAQ.md)
- [Community Notes](./COMMUNITY_NOTES.md)
- [Operator Journal](./OPERATOR_JOURNAL.md)
- [Example Configuration](./config.example.toml)

## Configuration

See `config.example.toml` for available example options. Always verify network values against current official QoreChain sources before using them in production.

## License

Apache 2.0
