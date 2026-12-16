package queries

import (
	"github.com/rs/zerolog"

	"github.com/cms-lab-core/cms-labs-api/backend/app/models"
	"github.com/cms-lab-core/cms-labs-api/shared/jsonrpc"
	"gorm.io/gorm"
)

type TokenAttemptQueries struct {
	DB     *gorm.DB
	Logger *zerolog.Logger
}

var (
	TokenAttemptNotFoundError = jsonrpc.NewRpcError(
		"token_attempt_not_found",
		"token attempt has not found",
	)
)

func (q *TokenAttemptQueries) GetByTokenId(tokenId string) (models.TokenAttempt, error) {
	entity := models.TokenAttempt{}
	q.DB.Where("token = ?", tokenId).Limit(1).Find(&entity)
	if entity.ID == 0 {
		return entity, TokenAttemptNotFoundError
	}
	return entity, nil
}

func (q *TokenAttemptQueries) GetByAuthCode(code string) (models.TokenAttempt, error) {
	entity := models.TokenAttempt{}
	q.DB.Where("authorization_code = ?", code).Limit(1).Find(&entity)
	if entity.ID == 0 {
		return entity, TokenAttemptNotFoundError
	}
	return entity, nil
}

func (q *TokenAttemptQueries) Upsert(entity *models.TokenAttempt) error {
	if entity.UserID != nil && entity.ServerID != nil {
		if err := q.DB.Where("user_id = ? AND server_id = ?", *entity.UserID, *entity.ServerID).Delete(&models.TokenAttempt{}).Error; err != nil {
			return err
		}
	}
	return q.DB.Create(entity).Error
}

func (q *TokenAttemptQueries) GetByParams(userID, serverID *uint) (models.TokenAttempt, error) {
	var entity models.TokenAttempt
	if serverID != nil && userID != nil {
		if err := q.DB.Where("user_id = ? AND server_id = ?", *userID, *serverID).Limit(1).Find(&entity).Error; err != nil {
			return entity, err
		}
	}
	if entity.ID == 0 {
		return entity, TokenAttemptNotFoundError
	}
	return entity, nil
}
