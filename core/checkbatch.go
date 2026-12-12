package core

// Размер круга проверок (настройка check.batch). CheckBatch (по умолчанию 200) рассчитан на слабое устройство и
// домашний роутер; у кого база из источников большая (десятки и сотни тысяч узлов), а устройство мощнее, за 200
// в круг не успевает дойти очередь до непроверенного хвоста базы — настройка поднимает (или опускает) это число
// вручную. CheckParallel (одновременные пробы) ею не трогается: там риск другой — перегрузка слабого роутера, не
// длина круга.
const SetCheckBatch = "check.batch"

var checkBatchSetting = openerIntSetting(SetCheckBatch, 50, 2000, true)

// checkBatchNow — сколько узлов брать в круг: настройка check.batch, если задана и не ноль, иначе CheckBatch.
func (c *Core) checkBatchNow() int {
	if v, ok, _ := c.st.Setting(SetCheckBatch); ok {
		if n := settingInt(v); n > 0 {
			return n
		}
	}
	return c.cfg.CheckBatch
}
