package handlers

import (
	"errors"
	"strconv"
)

const bitrixChildCardURLPrefix = "https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/"

var errInvalidBitrixCRMID = errors.New("invalid CRM ID for Bitrix card URL")

func bitrixChildCardURL(crmID string) (string, error) {
	if crmID == "" || crmID[0] == '0' {
		return "", errInvalidBitrixCRMID
	}
	for _, char := range crmID {
		if char < '0' || char > '9' {
			return "", errInvalidBitrixCRMID
		}
	}
	id, err := strconv.ParseInt(crmID, 10, 64)
	if err != nil || id <= 0 {
		return "", errInvalidBitrixCRMID
	}
	return bitrixChildCardURLPrefix + crmID + "/", nil
}
