package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"code.kilantis.com/ordos/internal/execution"
)

var ErrNoModelPrice = errors.New("model price not found")

// PutModelPrice creates or replaces a tariff. Fails with ErrNoModelPrice
// unless the model already has a tariff, or allowMissing is set to create it.
func (s *Store) PutModelPrice(ctx context.Context, price execution.ModelPrice, allowMissing bool) error {
	if err := price.Check(); err != nil {
		return err
	}
	data, err := json.Marshal(price)
	if err != nil {
		return err
	}
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		if allowMissing {
			_, err := tx.ExecContext(ctx, "INSERT INTO "+s.modelPrices+" (model,tariff) VALUES (?,?) ON CONFLICT(model) DO UPDATE SET tariff=excluded.tariff", price.Model, string(data))
			return err
		}
		result, err := tx.ExecContext(ctx, "UPDATE "+s.modelPrices+" SET tariff=? WHERE model=?", string(data), price.Model)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNoModelPrice
		}
		return nil
	})
}
func (s *Store) GetModelPrice(ctx context.Context, model string) (execution.ModelPrice, error) {
	var price execution.ModelPrice
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		var data string
		err := tx.QueryRowContext(ctx, "SELECT tariff FROM "+s.modelPrices+" WHERE model=?", model).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoModelPrice
		}
		if err != nil {
			return err
		}
		return json.Unmarshal([]byte(data), &price)
	})
	return price, err
}
func (s *Store) DeleteModelPrice(ctx context.Context, model string) error {
	return s.database.Write(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM "+s.modelPrices+" WHERE model=?", model)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n == 0 {
			return ErrNoModelPrice
		}
		return err
	})
}
func (s *Store) ListModelPrices(ctx context.Context, after string, limit int) ([]execution.ModelPrice, error) {
	if limit < 1 || limit > 200 {
		return nil, errors.New("price page limit must be between 1 and 200")
	}
	prices := []execution.ModelPrice{}
	err := s.database.Read(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT tariff FROM "+s.modelPrices+" WHERE model>? ORDER BY model LIMIT ?", after, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var data string
			if err := rows.Scan(&data); err != nil {
				return err
			}
			var price execution.ModelPrice
			if err := json.Unmarshal([]byte(data), &price); err != nil {
				return err
			}
			prices = append(prices, price)
		}
		return rows.Err()
	})
	return prices, err
}
