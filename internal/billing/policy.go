package billing

// Policy is the billing policy of one application: the gateway's defaults with the
// application's overrides already applied. The domain never knows which application
// it came from.
type Policy struct {
	TrialDays         int
	InvoiceLeadDays   int
	GraceDays         int
	DueReminderDays   int
	TrialReminderDays []int
}
