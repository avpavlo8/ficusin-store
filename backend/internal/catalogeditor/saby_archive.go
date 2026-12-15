package catalogeditor

// Operator hold on article 543. A missing catalogue export is not proof of
// archival or restoration. Keep the variant on hold across retries and new
// revisions until its exact Saby binding has been restored and verified.
const (
	SabyArchiveVariant = 11078
	SabyArchiveID      = "2350"
	SabyArchiveNumber  = "X2642321"
	SabyArchiveUUID    = "94606350-38ba-4153-a8c0-dc63bf709175"
	SabyArchiveMessage = "Отправка карточки и цены приостановлена. Артикул 543 находится в архиве СБИС. Возобновить обмен можно после восстановления карточки."
)

func SabyArchivePaused(channel string, variant int64) bool {
	return channel == "saby" && variant == SabyArchiveVariant
}
