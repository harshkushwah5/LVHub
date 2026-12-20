package main

import (
	"fmt"
	"os"
	"time"

	"github.com/harshkushwah5/LVHub/internal/config"
	"github.com/harshkushwah5/LVHub/internal/ops"
	"github.com/harshkushwah5/LVHub/internal/riskfreeze"
)

// freezeRisk records the effective risk limits and consensus mode in config/frozen_risk.json.
func freezeRisk(cfg *config.Config, effective riskfreeze.Limits, reason string, allowLooser bool) {
	ch, err := riskfreeze.Freeze(riskfreeze.DefaultFrozenPath, riskfreeze.DefaultLogPath, effective, cfg.ConsensusMode, reason, ops.Build(), allowLooser, time.Now())
	if err != nil {
		fmt.Println("freeze-risk refused:", err)
		os.Exit(1)
	}
	fmt.Printf("Risk limits frozen at %s (%s): %+v, consensus mode %s\n", ch.At, ch.Reason, ch.New, ch.NewMode)
}
