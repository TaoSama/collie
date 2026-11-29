package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

const (
	marketsKey           = "ext_markets"
	defaultMarketSeedKey = "ext_default_market_seeded"
	defaultMarketRepo    = "TaoSama/collie-extensions"
)

func decodeMarkets(raw string) ([]ExtMarket, error) {
	if raw == "" {
		return nil, nil
	}
	var markets []ExtMarket
	if err := json.Unmarshal([]byte(raw), &markets); err != nil {
		return nil, fmt.Errorf("扩展市场配置 ext_markets 已损坏：请先备份 hub 的 herd.db，再从有效备份恢复 kv 表中的 ext_markets 记录，或将其修正为合法 JSON 数组：%w", err)
	}
	return markets, nil
}

func (h *extHost) markets() []ExtMarket {
	out, err := h.readMarkets()
	if err != nil {
		log.Printf("ext: markets: %v", err)
	}
	return out
}

func (h *extHost) readMarkets() ([]ExtMarket, error) {
	raw, err := h.store.readKV(marketsKey)
	if err != nil {
		return nil, err
	}
	return decodeMarkets(raw)
}

func (h *extHost) saveMarkets(ms []ExtMarket) error {
	b, err := json.Marshal(ms)
	if err != nil {
		return err
	}
	return h.store.writeKV(marketsKey, string(b))
}

func (h *extHost) marketTokens() (map[string]string, error) {
	out := map[string]string{}
	b, err := os.ReadFile(filepath.Join(marketDir(h.home), "secrets.json"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取市场 Token：%w", err)
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("读取市场 Token：%w", err)
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

func (h *extHost) saveMarketTokens(tokens map[string]string) error {
	return writePrivate(filepath.Join(marketDir(h.home), "secrets.json"), tokens)
}

// Record the one-time addition with the list so an empty list after removal
// stays empty on subsequent starts. Preserve any existing configuration.
func (h *extHost) initDefaultMarket() error {
	tx, err := h.store.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			log.Printf("ext: roll back default market: %v", err)
		}
	}()
	res, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?, '1') ON CONFLICT(k) DO NOTHING`, defaultMarketSeedKey)
	if err != nil {
		return err
	}
	added, err := res.RowsAffected()
	if err != nil || added == 0 {
		return err
	}
	var raw string
	if err := tx.QueryRow(`SELECT v FROM kv WHERE k = ?`, marketsKey).Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	ms, err := decodeMarkets(raw)
	if err != nil {
		return err
	}
	if indexOfMarket(ms, defaultMarketRepo) < 0 {
		ms = append(ms, ExtMarket{Repo: defaultMarketRepo, Ref: "main", Name: "Collie 扩展市场"})
		b, err := json.Marshal(ms)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO kv(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, marketsKey, string(b)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func defaultMarketNeedsIndex(ms []ExtMarket) bool {
	i := indexOfMarket(ms, defaultMarketRepo)
	return i >= 0 && !ms[i].Disabled && ms[i].Checked.IsZero()
}

func (h *extHost) setMarketDisabled(ctx context.Context, repo string, disabled bool) error {
	h.marketMu.Lock()
	defer h.marketMu.Unlock()
	ms, err := h.readMarkets()
	if err != nil {
		return err
	}
	i := indexOfMarket(ms, repo)
	if i < 0 {
		return fmt.Errorf("没有这个市场：%s", repo)
	}
	if ms[i].Disabled == disabled {
		return nil
	}
	ms[i].Disabled = disabled
	if !disabled {
		h.readIndex(ctx, &ms[i])
	}
	return h.saveMarkets(ms)
}
