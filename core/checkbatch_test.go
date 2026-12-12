package core

import (
	"context"
	"fmt"
	"testing"
)

func TestCheckBatchSettingValidation(t *testing.T) {
	for _, v := range []string{"0", "50", "2000", "1000"} {
		if err := checkBatchSetting(v); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"-1", "49", "2001", "abc", ""} {
		if checkBatchSetting(v) == nil {
			t.Errorf("%q: ожидалась ошибка", v)
		}
	}
}

func TestCheckBatchSettingDefaultsToZero(t *testing.T) {
	c := newCore(t, t.TempDir())
	defer c.Close()
	if s, _ := c.Settings(); s[SetCheckBatch] != "0" {
		t.Fatalf("умолчание в списке настроек: %q", s[SetCheckBatch])
	}
	if n := c.checkBatchNow(); n != c.cfg.CheckBatch {
		t.Fatalf("без настройки должен действовать CheckBatch: %d != %d", n, c.cfg.CheckBatch)
	}
}

// Настройка check.batch переопределяет CheckBatch на отбор круга; "0" возвращает прежнее поведение.
func TestCheckBatchSettingOverridesBatch(t *testing.T) {
	fc := newFakeCheck()
	c := cfgCore(t, func(cfg *Config) { cfg.Check = fc.check; cfg.CheckBatch = 7 })
	for i := 0; i < 60; i++ {
		addNode(t, c, fmt.Sprint("n", i))
	}
	if err := c.SetSetting(SetCheckBatch, "55", "user"); err != nil {
		t.Fatal(err)
	}
	rep, err := c.CheckNow(context.Background(), CheckOptions{}, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Picked != 55 {
		t.Fatalf("настройка check.batch не применилась: %+v", rep)
	}
	if err := c.SetSetting(SetCheckBatch, "0", "user"); err != nil {
		t.Fatal(err)
	}
	rep2, err := c.CheckNow(context.Background(), CheckOptions{Force: true}, "auto")
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Picked != 7 {
		t.Fatalf("\"0\" должен означать CheckBatch по умолчанию: %+v", rep2)
	}
}
