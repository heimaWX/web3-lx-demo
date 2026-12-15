package database

const CreateAccountTable = `
CREATE TABLE IF NOT EXISTS account (
	id           SERIAL PRIMARY KEY,
	email        VARCHAR(128) NOT NULL DEFAULT '',
	address      VARCHAR(64)  NOT NULL UNIQUE,
	bnb_amount   NUMERIC(78, 0) NOT NULL DEFAULT 0,
	usdt_amount  NUMERIC(78, 0) NOT NULL DEFAULT 0,
	created_time TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_time TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
)`

const CreateTransactionTable = `
CREATE TABLE IF NOT EXISTS transaction (
	id            SERIAL PRIMARY KEY,
	tx_hash       VARCHAR(128) NOT NULL,
	block_number  BIGINT       NOT NULL,
	from_address  VARCHAR(64)  NOT NULL,
	to_address    VARCHAR(64)  NOT NULL,
	value         NUMERIC(78, 0) NOT NULL DEFAULT 0,
	token_address VARCHAR(64)  NOT NULL DEFAULT '',
	token_symbol  VARCHAR(16)  NOT NULL,
	status        INT          NOT NULL DEFAULT 0,
	created_time  TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
)`

const CreateWithdrawalTable = `
CREATE TABLE IF NOT EXISTS withdrawal (
	id           SERIAL PRIMARY KEY,
	account_id   INT          NOT NULL,
	amount       NUMERIC(78, 0) NOT NULL,
	token_symbol VARCHAR(16)  NOT NULL,
	to_address   VARCHAR(64)  NOT NULL,
	tx_hash      VARCHAR(128) NOT NULL DEFAULT '',
	status       VARCHAR(16)  NOT NULL DEFAULT 'init',
	created_time TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_time TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP
)`

const CreateIndexes = `
CREATE INDEX IF NOT EXISTS idx_account_address ON account (address);
CREATE INDEX IF NOT EXISTS idx_transaction_tx_hash ON transaction (tx_hash);
CREATE INDEX IF NOT EXISTS idx_withdrawal_status ON withdrawal (status);
`
