package ibapi

import (
	"fmt"
)

// OrderAllocation .
type OrderAllocation struct {
	Account         string
	Position        Decimal // UNSET_DECIMAL
	PositionDesired Decimal // UNSET_DECIMAL
	PositionAfter   Decimal // UNSET_DECIMAL
	DesiredAllocQty Decimal // UNSET_DECIMAL
	AllowedAllocQty Decimal // UNSET_DECIMAL
	IsMonetary      bool
}

func NewOrderAllocation() *OrderAllocation {
	oa := &OrderAllocation{}
	oa.Position = UNSET_DECIMAL
	oa.PositionDesired = UNSET_DECIMAL
	oa.PositionAfter = UNSET_DECIMAL
	oa.DesiredAllocQty = UNSET_DECIMAL
	oa.AllowedAllocQty = UNSET_DECIMAL
	return oa
}

func (oa OrderAllocation) String() string {
	return fmt.Sprint(
		"Account: ", oa.Account,
		", Position: ", DecimalMaxString(oa.Position),
		", PositionDesired: ", DecimalMaxString(oa.PositionDesired),
		", PositionAfter: ", DecimalMaxString(oa.PositionAfter),
		", DesiredAllocQty: ", DecimalMaxString(oa.DesiredAllocQty),
		", AllowedAllocQty: ", DecimalMaxString(oa.AllowedAllocQty),
		", IsMonetary: ", oa.IsMonetary,
	)
}

// OrderState .
type OrderState struct {
	Status string

	InitMarginBefore     string
	MaintMarginBefore    string
	EquityWithLoanBefore string
	InitMarginChange     string
	MaintMarginChange    string
	EquityWithLoanChange string
	InitMarginAfter      string
	MaintMarginAfter     string
	EquityWithLoanAfter  string

	CommissionAndFees              float64 // UNSET_FLOAT
	MinCommissionAndFees           float64 // UNSET_FLOAT
	MaxCommissionAndFees           float64 // UNSET_FLOAT
	CommissionAndFeesCurrency      string
	MarginCurrency                 string
	InitMarginBeforeOutsideRTH     float64 // UNSET_FLOAT
	MaintMarginBeforeOutsideRTH    float64 // UNSET_FLOAT
	EquityWithLoanBeforeOutsideRTH float64 // UNSET_FLOAT
	InitMarginChangeOutsideRTH     float64 // UNSET_FLOAT
	MaintMarginChangeOutsideRTH    float64 // UNSET_FLOAT
	EquityWithLoanChangeOutsideRTH float64 // UNSET_FLOAT
	InitMarginAfterOutsideRTH      float64 // UNSET_FLOAT
	MaintMarginAfterOutsideRTH     float64 // UNSET_FLOAT
	EquityWithLoanAfterOutsideRTH  float64 // UNSET_FLOAT
	SuggestedSize                  Decimal // UNSET_DECIMAL
	RejectReason                   string
	OrderAllocations               []*OrderAllocation
	WarningText                    string

	CompletedTime   string
	CompletedStatus string

	AveragePrice                 float64 // UNSET_FLOAT
	SubmittedQuantity            Decimal // UNSET_DECIMAL
	CurrentPrice                 float64 // UNSET_FLOAT
	BrokerToClientAssignedNumber string
	ExchangeToFund               string
	RecentSubmitModifyTime       string
	SubmitTime                   string
	RoutingStrategy              string
	AssignedTo                   string
	TrailingKey                  string
	CrossType                    string
	TicketOwnerSession           string
	ScaleProgress                int64 // UNSET_INT
}

func NewOrderState() *OrderState {
	os := &OrderState{}
	os.CommissionAndFees = UNSET_FLOAT
	os.MinCommissionAndFees = UNSET_FLOAT
	os.MaxCommissionAndFees = UNSET_FLOAT
	os.InitMarginBeforeOutsideRTH = UNSET_FLOAT
	os.MaintMarginBeforeOutsideRTH = UNSET_FLOAT
	os.EquityWithLoanBeforeOutsideRTH = UNSET_FLOAT
	os.InitMarginChangeOutsideRTH = UNSET_FLOAT
	os.MaintMarginChangeOutsideRTH = UNSET_FLOAT
	os.EquityWithLoanChangeOutsideRTH = UNSET_FLOAT
	os.InitMarginAfterOutsideRTH = UNSET_FLOAT
	os.MaintMarginAfterOutsideRTH = UNSET_FLOAT
	os.EquityWithLoanAfterOutsideRTH = UNSET_FLOAT
	os.SuggestedSize = UNSET_DECIMAL
	os.AveragePrice = UNSET_FLOAT
	os.SubmittedQuantity = UNSET_DECIMAL
	os.CurrentPrice = UNSET_FLOAT
	os.ScaleProgress = UNSET_INT

	return os
}

func (os OrderState) String() string {
	s := fmt.Sprint(
		"Status: ", os.Status,
		", InitMarginBefore: ", os.InitMarginBefore,
		", MaintMarginBefore: ", os.MaintMarginBefore,
		", EquityWithLoanBefore: ", os.EquityWithLoanBefore,
		", InitMarginChange: ", os.InitMarginChange,
		", MaintMarginChange: ", os.MaintMarginChange,
		", EquityWithLoanChange: ", os.EquityWithLoanChange,
		", InitMarginAfter: ", os.InitMarginAfter,
		", MaintMarginAfter: ", os.MaintMarginAfter,
		", EquityWithLoanAfter: ", os.EquityWithLoanAfter,
		", CommissionAndFees: ", FloatMaxString(os.CommissionAndFees),
		", MinCommissionAndFees: ", FloatMaxString(os.MinCommissionAndFees),
		", MaxCommissionAndFees: ", FloatMaxString(os.MaxCommissionAndFees),
		", CommissionAndFeesCurrency: ", os.CommissionAndFeesCurrency,
		", MarginCurrency: ", os.MarginCurrency,
		", InitMarginBeforeOutsideRTH: ", FloatMaxString(os.InitMarginBeforeOutsideRTH),
		", MaintMarginBeforeOutsideRTH: ", FloatMaxString(os.MaintMarginBeforeOutsideRTH),
		", EquityWithLoanBeforeOutsideRTH: ", FloatMaxString(os.EquityWithLoanBeforeOutsideRTH),
		", InitMarginChangeOutsideRTH: ", FloatMaxString(os.InitMarginChangeOutsideRTH),
		", MaintMarginChangeOutsideRTH: ", FloatMaxString(os.MaintMarginChangeOutsideRTH),
		", EquityWithLoanChangeOutsideRTH: ", FloatMaxString(os.EquityWithLoanChangeOutsideRTH),
		", InitMarginAfterOutsideRTH: ", FloatMaxString(os.InitMarginAfterOutsideRTH),
		", MaintMarginAfterOutsideRTH: ", FloatMaxString(os.MaintMarginAfterOutsideRTH),
		", EquityWithLoanAfterOutsideRTH: ", FloatMaxString(os.EquityWithLoanAfterOutsideRTH),
		", SuggestedSize: ", DecimalMaxString(os.SuggestedSize),
		", RejectReason: ", os.RejectReason,
		", WarningText: ", os.WarningText,
		", CompletedTime: ", os.CompletedTime,
		", CompletedStatus: ", os.CompletedStatus,
		", AveragePrice: ", FloatMaxString(os.AveragePrice),
		", SubmittedQuantity: ", DecimalMaxString(os.SubmittedQuantity),
		", CurrentPrice: ", FloatMaxString(os.CurrentPrice),
		", BrokerToClientAssignedNumber: ", os.BrokerToClientAssignedNumber,
		", ExchangeToFund: ", os.ExchangeToFund,
		", RecentSubmitModifyTime: ", os.RecentSubmitModifyTime,
		", SubmitTime: ", os.SubmitTime,
		", RoutingStrategy: ", os.RoutingStrategy,
		", AssignedTo: ", os.AssignedTo,
		", TrailingKey: ", os.TrailingKey,
		", CrossType: ", os.CrossType,
		", TicketOwnerSession: ", os.TicketOwnerSession,
		", ScaleProgress: ", IntMaxString(os.ScaleProgress),
	)

	if os.OrderAllocations != nil {
		s += ", OrderAllocations: "
		for _, oa := range os.OrderAllocations {
			s += "[" + oa.String() + "]"
		}
	}

	return s
}
