package optstats

import (
	"github.com/genshinsim/gcsim/pkg/core"
	"github.com/genshinsim/gcsim/pkg/core/attributes"
	"github.com/genshinsim/gcsim/pkg/core/event"
	"github.com/genshinsim/gcsim/pkg/core/info"
)

type CustomDamageStatsBuffer struct {
	CryoResoAffectedDmg []float64
	TotalDmg            []float64
}

func CryoResoUptimeStat(core *core.Core) (CollectorCustomStats[CustomDamageStatsBuffer], error) {
	out := CustomDamageStatsBuffer{
		CryoResoAffectedDmg: make([]float64, len(core.Player.Chars())),
		TotalDmg:            make([]float64, len(core.Player.Chars())),
	}

	chars := core.Player.Chars()
	if len(chars) < 4 {
		return &out, nil // no resonance if less than 4 chars
	}

	cryoCount := 0
	for _, char := range chars {
		if char.Base.Element == attributes.Cryo {
			cryoCount++
		}
	}
	if cryoCount < 2 {
		return &out, nil // no resonance if less than 2 cryo chars
	}

	core.Events.Subscribe(event.OnEnemyDamage, func(args ...any) {
		target := args[0].(info.Target)
		enemy, ok := target.(info.Reactable)
		if !ok {
			return
		}
		attack := args[1].(*info.AttackEvent)
		damage := args[2].(float64)
		crit := args[3].(bool)

		// TODO: validate if this is still true?
		// No need to pull damage stats for non-enemies
		if target.Type() != info.TargettableEnemy {
			return
		}
		cr := attack.Snapshot.Stats[attributes.CR]
		cd := attack.Snapshot.Stats[attributes.CD]

		// TODO: Do we need to ensure that 1 + cd > 0 ?
		if crit && 1+cd > 0 {
			damage /= (1 + cd)
		}

		if cr < 0.15 {
			// this hit either cannot crit or the crit rate is too low to matter
			return
		}

		if cr > 1.15 {
			// the crit rate is too high to matter
			return
		}

		out.TotalDmg[attack.Info.ActorIndex] += damage
		if enemy.AuraContains(attributes.Cryo) || enemy.AuraContains(attributes.Frozen) {
			out.CryoResoAffectedDmg[attack.Info.ActorIndex] += damage
		}
	}, "cryo-reso-dmg-log")
	return &out, nil
}

func (b CustomDamageStatsBuffer) Flush(core *core.Core) CustomDamageStatsBuffer {
	return b
}

type CustomCryoResoAggBuffer struct {
	AffectedDmg []float64
}

func NewDamageAggBuffer(cfg *info.ActionList) CustomCryoResoAggBuffer {
	charCount := len(cfg.Characters)
	return CustomCryoResoAggBuffer{
		AffectedDmg: make([]float64, charCount),
	}
}

func (agg *CustomCryoResoAggBuffer) Add(b CustomDamageStatsBuffer) {
	for i := range b.CryoResoAffectedDmg {
		if b.TotalDmg[i] == 0 {
			agg.AffectedDmg[i] = 0
			continue
		}
		charDamageUptime := b.CryoResoAffectedDmg[i] / b.TotalDmg[i]
		agg.AffectedDmg[i] = charDamageUptime
	}
}

func (agg *CustomCryoResoAggBuffer) Flush() {}
