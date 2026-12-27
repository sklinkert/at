module example.com/custom-strategy

go 1.26.0

// Only for the copy inside the at repository. Remove this line in your own project.
replace github.com/sklinkert/at => ../..

require (
	github.com/shopspring/decimal v1.6.0
	github.com/sklinkert/at v0.0.0-00010101000000-000000000000
)

require (
	github.com/google/uuid v1.6.0 // indirect
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/jinzhu/copier v0.4.0 // indirect
	github.com/jinzhu/inflection v1.0.0 // indirect
	github.com/jinzhu/now v1.1.5 // indirect
	github.com/mattn/go-sqlite3 v1.14.48 // indirect
	github.com/preichenberger/go-coinbasepro/v2 v2.1.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	gorm.io/driver/sqlite v1.6.0 // indirect
	gorm.io/gorm v1.31.2 // indirect
	ta-lib.github.io/go v0.8.4 // indirect
)
