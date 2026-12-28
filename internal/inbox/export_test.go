package inbox

// BeforeCrewSwap runs between an accept's or undo's check and its write.
var BeforeCrewSwap = &beforeCrewSwap

// AfterCrewSwap and AfterCrewAnswer run where a crash leaves an accept or an undo halfway.
var (
	AfterCrewSwap   = &afterCrewSwap
	AfterCrewAnswer = &afterCrewAnswer
)
