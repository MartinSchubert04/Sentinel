package server

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/MartinSchubert04/sentinel/internal/store"
)

func (s *Server) maxBytes() int64 {
	return int64(store.Float(s.settings.store, "core.db_max_bytes", 1<<30))
}

// budgetLoop revisa el tamaño de la base cada 10 minutos (la primera vez al minuto).
func (s *Server) budgetLoop(ctx context.Context) {
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = 10 * time.Minute
		if err := s.enforceBudget(ctx); err != nil && ctx.Err() == nil {
			s.log.Log("warn", "core", "no se pudo revisar el tamaño de la base", "err", err)
		}
	}
}

// enforceBudget: si la base pasa el tope, les pide a los módulos que más se pasaron de su parte
// que borren lo más viejo y después devuelve las páginas libres al disco.
func (s *Server) enforceBudget(ctx context.Context) error {
	limit := s.maxBytes()
	total, free, err := store.Size(ctx, s.db)
	if err != nil {
		return err
	}
	if used := total - free; used > limit {
		excess := used - limit + limit/20 // un 5 % de aire para no podar en cada vuelta
		shares, sizes, pruners := s.budget.Parts()
		type over struct {
			name string
			over int64 // bytes por encima de su parte (negativo si está debajo)
		}
		var list []over
		for name, share := range shares {
			var b int64
			if f := sizes[name]; f != nil {
				b = f()
			}
			list = append(list, over{name, b - int64(share*float64(limit))})
		}
		slices.SortFunc(list, func(a, b over) int { return cmp.Compare(b.over, a.over) })
		for i, o := range list {
			if excess <= 0 {
				break
			}
			n := o.over
			if n <= 0 {
				if i > 0 {
					break // los demás están dentro de su parte
				}
				n = excess // nadie se pasó: la base crece por algo sin registrar; se le saca al primero
			}
			n = min(n, excess)
			if pruners[o.name] == nil {
				continue
			}
			s.log.Log("info", "core", "la base pasó el tope: se borra lo más viejo", "module", o.name, "bytes", n)
			if err := pruners[o.name](ctx, n); err != nil {
				s.log.Log("warn", o.name, "el pruner falló", "err", err)
				continue
			}
			excess -= n
		}
	}
	// Devolver al disco lo que quedó libre (auto_vacuum incremental).
	if _, free, err = store.Size(ctx, s.db); err == nil && free > 0 {
		_, err = s.db.ExecContext(ctx, `PRAGMA incremental_vacuum`)
	}
	return err
}
