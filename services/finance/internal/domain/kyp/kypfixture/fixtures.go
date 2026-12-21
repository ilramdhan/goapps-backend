// Package kypfixture holds minimal transcripts of the 10 KYP PDFs in .docs-me/KYP/
// (BELMONT, CITRA-6, HELIOS-2, INFINITY, LIZA, MAGIC-1, NELSON-1, SPARTA, STAGE,
// VELOURA) as kyp.Content, for domain and integration tests (K004).
//
// Transcription limits of the KD-02 model, kept as-is on purpose:
//   - material-to-material arrows of the flow chart (POY -> DTY/ATY, with X3) are not
//     stored: materials have no inputs, so only step inputs carry ends;
//   - ply counts in the denier/filament columns ("300/4", "96/4") are stored as the
//     base numbers (300, 96) because denier/filament are integers.
//
// Labels follow the flow chart where it disagrees with the process table (NELSON-1, BELMONT).
package kypfixture

import "github.com/mutugading/goapps-backend/services/finance/internal/domain/kyp"

const crossRound = "RND"

// Machine ids used by the fixtures (mst_machine.mc_id); integration tests insert them.
const (
	MachineTVP3 = "00000000-0000-4000-8000-00000000c003"
	MachineMCD3 = "00000000-0000-4000-8000-00000000d003"
)

// Machines maps the fixture machine ids to their codes.
var Machines = map[string]string{MachineTVP3: "TVP-3", MachineMCD3: "MCD-3"}

// All returns every fixture by KYP name.
func All() map[string]kyp.Content {
	return map[string]kyp.Content{
		"BELMONT": Belmont(), "CITRA-6": Citra6(), "HELIOS-2": Helios2(), "INFINITY": Infinity(), "LIZA": Liza(),
		"MAGIC-1": Magic1(), "NELSON-1": Nelson1(), "SPARTA": Sparta(), "STAGE": Stage(), "VELOURA": Veloura(),
	}
}

func mat(ref string, group int32, typ string, denier, filament int32, luster, shade string) kyp.Material {
	return kyp.Material{RefKey: ref, GroupNo: group, MaterialTypeCode: typ, Denier: denier, Filament: filament,
		Luster: luster, ShadeName: shade}
}

func fromMat(ref string, ends int32) kyp.StepInput {
	return kyp.StepInput{SourceType: kyp.SourceMaterial, SourceRef: ref, Ends: ends}
}

// fromStep is an input from another step; a step output always enters as one end (X1).
func fromStep(label string) kyp.StepInput {
	return kyp.StepInput{SourceType: kyp.SourceStep, SourceRef: label, Ends: 1}
}

func at(in kyp.StepInput, p kyp.Position) kyp.StepInput {
	in.Position = p
	return in
}

func step(label, process string, sort int32, output string, inputs ...kyp.StepInput) kyp.Step {
	for i := range inputs {
		inputs[i].SortOrder = int32(i) //nolint:gosec // at most a handful of inputs per fixture step
	}
	return kyp.Step{Label: label, ProcessTypeCode: process, SortOrder: sort, OutputText: output, Inputs: inputs}
}

// chain appends steps that each consume the previous one (X1), starting after prev.
func chain(steps []kyp.Step, prev string, next ...kyp.Step) []kyp.Step {
	for _, s := range next {
		s.Inputs = []kyp.StepInput{fromStep(prev)}
		steps = append(steps, s)
		prev = s.Label
	}
	return steps
}

func meerabahParams(positions string) []kyp.StepParam {
	rows := [][3]string{
		{"PRIMARY TEMPERATURE", "115", "°C"}, {"SECONDARY TEMPERATURE T1", "160", "°C"},
		{"SECONDARY TEMPERATURE T2", "160", "°C"}, {"YARN/COILER SPEED", "200", "Mpm"},
		{"YARN CRAWL (BELT) SPEED/LAYING", "100", "Mpm"}, {"CYCLE TIME (T1 START - T2 END)", "68", "%"},
		{"WINDER TENSION", "-", ""}, {"DOFFING TIME", "-", ""}, {"DELAY TIME", "-", ""}, {"STEAM PRESSURE", "-", ""},
		{"POSISI/TRACK", positions, "POSISI"}, {"PACKAGE WEIGHT", "2.0", "KG"},
	}
	out := make([]kyp.StepParam, len(rows))
	for i, r := range rows {
		out[i] = kyp.StepParam{Label: r[0], Value: r[1], Unit: r[2], SortOrder: int32(i)} //nolint:gosec // 12 rows
	}
	return out
}

func packing(final, kg string) kyp.Packing {
	return kyp.Packing{FinalDescription: final, PackingWeightKg: kg}
}

// Helios2 is HELIOS-2: three ATY yarns cabled twice (A, B) then heatset (C, machine TVP-3).
func Helios2() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 72, "DSD- ALIMA GY 7347-03", ""),
		mat("POY2", 1, "BASE_POY", 500, 72, "DSD-GUNMETAL GY 7467-01", ""),
		mat("POY3", 1, "BASE_POY", 500, 72, "DSD-JET BLACK Z114S", ""),
		mat("ATY1", 1, "ATY", 1800, 432, "", "ALIMA GY + GUNMETAL GY"),
		mat("ATY2", 1, "ATY", 1800, 432, "", "GUNMETAL GY + JET BLACK"),
		mat("ATY3", 1, "ATY", 1800, 432, "", "JET BLACK + ALIMA GY"),
	}
	for i := range ms {
		ms[i].CrossSection, ms[i].SortOrder = crossRound, int32(i) //nolint:gosec // 6 rows
	}
	ms[0].ItemCode, ms[1].ItemCode, ms[2].ItemCode = "A1F2AC9", "A1F2R22", "78K4U01"
	ms[3].TrialCode, ms[4].TrialCode, ms[5].TrialCode = "SR 326", "SR 327", "SR 328"
	a := step("A", "CABLING", 1, `TCY 3600/864-210 TPM "S"`,
		at(fromMat("ATY1", 1), kyp.PositionTop), at(fromMat("ATY2", 1), kyp.PositionBottom))
	a.TPM, a.TwistDirection = "210", kyp.TwistS
	b := step("B", "CABLING", 2, `TCY 5400/1296-210 TPM "S"`,
		at(fromMat("ATY3", 1), kyp.PositionTop), at(fromStep("A"), kyp.PositionBottom))
	b.TPM, b.TwistDirection = "210", kyp.TwistS
	c := step("C", "SUPERBA_HEATSET", 3, "", fromStep("B"))
	c.Machines = []kyp.StepMachine{{MachineID: MachineTVP3}}
	return kyp.Content{
		Header: kyp.Header{ClassificationCode: "DOPEDYED", DevelopmentDate: "2026-11-02",
			ProductDescription: "TTM 5400 HELIOS-2"},
		Materials: ms, Steps: []kyp.Step{a, b, c}, Packing: packing("", "2"),
		Notes: "TRIAL WE USED POY 250/36 WITH DOUBLE CREAL PROCESS",
	}
}

// Stage is STAGE: two raw material groups, autoclave A feeding the parallel plies B1/B2,
// cabling C (TOP B1, BOTTOM B2) and Meerabah heatset D with parameters.
func Stage() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 96, "DBR", "GORDIN BN BR 6358-01"),
		mat("DTY1", 1, "DTY", 300, 96, "DBR SH NI S", "GORDIN BN BR"),
		mat("POY2", 2, "BASE_POY", 500, 96, "DBR", "DELMORA BG BR"),
		mat("DTY2", 2, "DTY", 300, 96, "DBR SH NI S", "DELMORA BG BR"),
	}
	for i := range ms {
		ms[i].CrossSection, ms[i].SortOrder = "TBL", int32(i) //nolint:gosec // 4 rows
	}
	a := step("A", "AUTOCLAVE", 1, "HEATSET BOBBIN 110/60", fromMat("DTY1", 1), fromMat("DTY2", 1))
	b1 := step("B1", "PLY", 2, "900/288 HIM GORDIN BN BR", fromMat("DTY1", 2), fromStep("A"))
	b2 := step("B2", "PLY", 3, "900/288 HIM DELMORA BG BR", fromMat("DTY2", 2), fromStep("A"))
	c := step("C", "CABLING", 4, `TCY 1800/576-250 "S"`,
		at(fromStep("B1"), kyp.PositionTop), at(fromStep("B2"), kyp.PositionBottom))
	c.TPM, c.TwistDirection = "250", kyp.TwistS
	d := step("D", "MEERABAH_HEATSET", 5, "", fromStep("C"))
	d.Params = meerabahParams("10")
	return kyp.Content{
		Header: kyp.Header{ClassificationCode: "MELANGE_DOPEDYED", DevelopmentDate: "2026-09-17",
			ProductDescription: "TCM 1800 STAGE", CustomerName: "BROTHER"},
		Materials: ms, Steps: []kyp.Step{a, b1, b2, c, d}, Packing: packing("", "2.5"),
	}
}

// Belmont is BELMONT: ply A of DTY + cationic DTY, cabling B, then a hank chain of
// 8 processes whose order is not alphabetical (D -> F -> E -> G, PRD section 4).
func Belmont() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 250, 144, "SD", ""),
		mat("DTY1", 1, "DTY", 150, 144, "SD SH NI S", "SD"),
		mat("CDTY1", 1, "CATIONIC_DTY", 160, 144, "BR CD", ""),
	}
	ms[0].CrossSection, ms[0].ItemCode = crossRound, "11F7S16"
	ms[1].CrossSection, ms[1].TrialCode, ms[1].SortOrder = crossRound, "SR-324", 1
	ms[2].ItemCode, ms[2].SortOrder = "RMT000044", 2
	a := step("A", "PLY", 1, "1240/1152 LIM", fromMat("DTY1", 4), fromMat("CDTY1", 4))
	b := step("B", "CABLING", 2, `TCY 2480/2304-120 TPM "S"`,
		at(fromStep("A"), kyp.PositionTop), at(fromStep("A"), kyp.PositionBottom))
	b.TPM, b.TwistDirection = "120", kyp.TwistS
	steps := chain([]kyp.Step{a, b}, "B",
		step("C", "HANK_WINDER", 3, "2480/2304-120 WINDER SPEED MAX 250 MPM @1KG"),
		step("D", "PRE_HEATSET", 4, "2480/2304-120 TEMP. 110 DEGREE CYCLE TIME 25 MINUTE"),
		step("F", "SPACE_DYEING", 5, "POLYESTER + CATIONIC"),
		step("E", "COLOR_FIXING", 6, "TEMP. 125 DEGREE CYCLE TIME 30 MINUTE"),
		step("G", "WASHING_SOFTENING", 7, "WASHING + SOFTENING"),
		step("H", "HIDRO_EXTRACT", 8, "WITH JAITEX HIDRO EXTRACTION"),
		step("I", "DRYING", 9, "WITH JAITEX HANK DRYER"),
		step("J", "HANK_TO_CONE", 10, "2480/2304-120 AMX SPEED 250 MPM"),
	)
	return kyp.Content{
		Header: kyp.Header{ClassificationCode: "HANK_SPACEDYED", DevelopmentDate: "2026-11-02",
			ProductDescription: "TCH 2400 BELMONT", CustomerName: "INTESA"},
		Materials: ms, Steps: steps, Packing: packing("", "2.0"),
	}
}

// Citra6 is CITRA-6: ply A (X8), cabling B with A on both TOP and BOTTOM, Meerabah C.
func Citra6() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 310, 288, "DSD", "LAND BROWN"),
		mat("DTY1", 1, "DTY", 190, 288, "DSD DH LIM Z", "LAND BROWN"),
	}
	a := step("A", "PLY", 1, "DTY 190/288X8 DSD DH LIM (NIPS HANYA UNTUK MEREKATKAN)", fromMat("DTY1", 8))
	b := step("B", "CABLING", 2, `3040/4608 -140 TPM "Z" SET`,
		at(fromStep("A"), kyp.PositionTop), at(fromStep("A"), kyp.PositionBottom))
	b.TPM, b.TwistDirection = "140", kyp.TwistZ
	c := step("C", "MEERABAH_HEATSET", 3, "", fromStep("B"))
	c.Params = meerabahParams("16")
	return kyp.Content{
		Header:    kyp.Header{DevelopmentDate: "2025-04-25", ProductDescription: "TCM 3040 CITRA-6", CustomerName: "CLASSIC PRIMA", SrNo: "SMA 279/2025"},
		Materials: ms, Steps: []kyp.Step{a, b, c}, Packing: packing("FINAL : TCM 3040 CITRA-6", "2.0"),
	}
}

// Infinity is INFINITY: TFO A on the ATY, then a linear hank chain B..I.
func Infinity() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 96, "SD", ""),
		mat("DTY1", 1, "DTY", 300, 96, "SD SH NI", "SD"),
		mat("ATY1", 1, "ATY", 1500, 480, "HYBRID", ""),
	}
	ms[2].TrialCode = "SR-229A"
	a := step("A", "TFO", 1, `1500/480-100 TPM "S"`, fromMat("ATY1", 1))
	a.TPM, a.TwistDirection = "100", kyp.TwistS
	steps := chain([]kyp.Step{a}, "A",
		step("B", "HANK_WINDER", 2, "1500/480-100 WINDER SPEED MAX 250 MPM @0.5KG"),
		step("C", "PRE_HEATSET", 3, "1500/480-100 TEMP. 110 DEGREE CYCLE TIME 25 MINUTE"),
		step("D", "SPACE_DYEING", 4, "WEAVETEX HANK SPACEDYING"),
		step("E", "COLOR_FIXING", 5, "TEMP. 125 DEGREE CYCLE TIME 45 MINUTE"),
		step("F", "WASHING", 6, "WITH JAITEX ARM WASHING"),
		step("G", "HIDRO_EXTRACT", 7, "WITH JAITEX HIDRO EXTRACTION"),
		step("H", "DRYING", 8, "WITH JAITEX HANK DRYER"),
		step("I", "HANK_TO_CONE", 9, "1500 DENIER AMX SPEED 250 MPM"),
	)
	return kyp.Content{
		Header:    kyp.Header{ClassificationCode: "HANK_SPACEDYED", DevelopmentDate: "2026-04-23", ProductDescription: "TTH 1500 INFINITY"},
		Materials: ms, Steps: steps, Packing: packing("", "2.0"),
	}
}

// Liza is LIZA: ply A (X5), TFO B, Superba dyeing C on two machines.
func Liza() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 96, "BR", ""),
		mat("DTY1", 1, "DTY", 300, 96, "SH NI", "BR"),
	}
	ms[0].SuitableLine = "D"
	a := step("A", "PLY", 1, "DTY 300/96X5", fromMat("DTY1", 5))
	b := step("B", "TFO", 2, `1500/480-140 TPM "S"`, fromStep("A"))
	b.TPM, b.TwistDirection = "140", kyp.TwistS
	c := step("C", "SUPERBA_DYEING", 3, "", fromStep("B"))
	c.Machines = []kyp.StepMachine{{MachineID: MachineTVP3}, {MachineID: MachineMCD3}}
	return kyp.Content{
		Header:    kyp.Header{ClassificationCode: "SPACE_DYED", ProductDescription: "TTS 1500 LIZA", CustomerName: "UGURSER"},
		Materials: ms, Steps: []kyp.Step{a, b, c}, Packing: packing("FINAL: TTS 1500 LIZA", "2.0"),
	}
}

// Magic1 is MAGIC-1: Superba dyeing A on group 1, ply B joins A with the group 2 DTY.
func Magic1() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 96, "BR", ""),
		mat("DTY1", 1, "DTY", 300, 96, "BR LSDH HIM SSSS", "BR"),
		mat("POY2", 2, "BASE_POY", 500, 96, "DBR", ""),
		mat("DTY2", 2, "DTY", 300, 96, "DBR LSDH NI SSSS", "PHINISI CREAM BR"),
	}
	a := step("A", "SUPERBA_DYEING", 1, "DTY 300/96/4 BR LSDH HIM", fromMat("DTY1", 1))
	a.Machines = []kyp.StepMachine{{MachineID: MachineMCD3}, {MachineID: MachineTVP3}}
	b := step("B", "PLY", 2, "2400/768 LIM", fromStep("A"), fromMat("DTY2", 1))
	c := step("C", "CARPET_TWISTER", 3, `TTY 2400/768-150 TPM "S"`, fromStep("B"))
	c.TPM, c.TwistDirection = "150", kyp.TwistS
	d := step("D", "MEERABAH_HEATSET", 4, "", fromStep("C"))
	d.Params = meerabahParams("16")
	return kyp.Content{
		Header:    kyp.Header{DevelopmentDate: "2025-11-03", ProductDescription: "TSM 2400 MAGIC-1", CustomerName: "TRIAL"},
		Materials: ms, Steps: []kyp.Step{a, b, c, d}, Packing: packing("FINAL: TSM 2400 MAGIC-1", "2.3"),
	}
}

// Nelson1 is NELSON-1: cabling B (A TOP + A BOTTOM), cabling C with an additional creel
// of low melt yarn (no position), then a hank chain D..K.
func Nelson1() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 144, "BRIGHT", ""),
		mat("DTY1", 1, "DTY", 300, 144, "BR TBL SH NI SZ", "BRIGHT"),
		mat("LMY1", 2, "LOW_MELT_YARN", 150, 24, "", ""),
	}
	a := step("A", "PLY", 1, "4800/2304 BR SH LIM", fromMat("DTY1", 8))
	b := step("B", "CABLING", 2, "TCY 9600/4608-40 TPM",
		at(fromStep("A"), kyp.PositionTop), at(fromStep("A"), kyp.PositionBottom))
	c := step("C", "CABLING", 3, `TCY 14550/6936-40 TPM "S"`,
		at(fromStep("A"), kyp.PositionTop), at(fromStep("B"), kyp.PositionBottom), fromMat("LMY1", 1))
	c.TPM, c.TwistDirection = "40", kyp.TwistS
	steps := chain([]kyp.Step{a, b, c}, "C",
		step("D", "HANK_WINDER", 4, "14550/6936-40 WINDER SPEED MAX 250 MPM @1KG"),
		step("E", "PRE_HEATSET", 5, "14550/6936-40 TEMP. 100 DEGREE CYCLE TIME 20 MINUTE"),
		step("F", "SPACE_DYEING", 6, "WEAVETEX HANK SPACEDYING"),
		step("G", "COLOR_FIXING", 7, "TEMP. 125 DEGREE CYCLE TIME 45 MINUTE"),
		step("H", "WASHING_SOFTENING", 8, "WASHING + SOFTENING 4KG"),
		step("I", "HIDRO_EXTRACT", 9, "WITH JAITEX HIDRO EXTRACTION"),
		step("J", "DRYING", 10, "WITH JAITEX HANK DRYER"),
		step("K", "HANK_TO_CONE", 11, "14550/6936-40 DENIER AMX SPEED 250 MPM"),
	)
	return kyp.Content{
		Header:    kyp.Header{ClassificationCode: "HANK_SPACEDYED", DevelopmentDate: "2026-01-02", ProductDescription: "TCH 14550 NELSON-1", CustomerName: "VALENTINE"},
		Materials: ms, Steps: steps, Packing: packing("", "2.0"),
	}
}

// Sparta is SPARTA: two TFO branches (A; B -> C) joined by the assembly winder D,
// then cabling E and a hank chain F..M.
func Sparta() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 144, "BR", ""),
		mat("DTY1", 1, "DTY", 300, 144, "BR DH LIM SZS", "BR"),
		mat("DTY2", 2, "CATIONIC_DTY", 150, 144, "BRIGHT RW SIM", "BR"),
	}
	ms[1].TrialCode, ms[2].ItemCode = "SR-IN 36", "RMT0000032"
	a := step("A", "TFO", 1, `TTY 900/432-250 TPM "S"`, fromMat("DTY1", 1))
	b := step("B", "PLY", 2, "150/144 CATIONIC RW SIM X 6 LIM (HANYA MENYATUKAN)", fromMat("DTY2", 6))
	c := step("C", "TFO", 3, `TTY 900/864-100 TPM "S"`, fromStep("B"))
	d := step("D", "ASSEMBLY_WINDER", 4, "", fromStep("A"), at(fromStep("C"), kyp.PositionBottom))
	e := step("E", "CABLING", 5, `TTY 1800/1296-60 TPM "Z"`, fromStep("D"))
	e.TPM, e.TwistDirection = "60", kyp.TwistZ
	steps := chain([]kyp.Step{a, b, c, d, e}, "E",
		step("F", "HANK_WINDER", 6, "TTY 1800/1296-60 WINDER SPEED MAX 250 MPM @1KG"),
		step("G", "PRE_HEATSET", 7, "TTY 1800/1296-60 TEMP. 95 DEGREE CYCLE TIME 45 MINUTE"),
		step("H", "SPACE_DYEING", 8, "CATIONIC + POLYESTER"),
		step("I", "COLOR_FIXING", 9, "TEMP. 125 DEGREE CYCLE TIME 45 MINUTE"),
		step("J", "WASHING", 10, "WASHING"),
		step("K", "HIDRO_EXTRACT", 11, "WITH JAITEX HIDRO EXTRACTION"),
		step("L", "DRYING", 12, "WITH JAITEX HANK DRYER"),
		step("M", "HANK_TO_CONE", 13, "TTY 1800/1296-60 AMX SPEED 250 MPM"),
	)
	return kyp.Content{
		Header:    kyp.Header{ClassificationCode: "HANK_SPACEDYED", DevelopmentDate: "2026-08-19", ProductDescription: "TTH 1800 SPARTA", CustomerName: "KARMEN INTESA"},
		Materials: ms, Steps: steps, Packing: packing("", "2.0"),
	}
}

// Veloura is VELOURA: autoclave A and the raw DTY both feed ply B, then a hank chain C..I.
func Veloura() kyp.Content {
	ms := []kyp.Material{
		mat("POY1", 1, "BASE_POY", 500, 96, "SD", ""),
		mat("DTY1", 1, "DTY", 300, 96, "SD DH NI 2Z2S", "SD"),
	}
	ms[1].ItemCode = "1P15X0129"
	a := step("A", "AUTOCLAVE", 1, "HEATSET BOBBIN 95/45", fromMat("DTY1", 1))
	b := step("B", "PLY", 2, "PTY 2400/768 HIM", fromStep("A"), fromMat("DTY1", 1))
	steps := chain([]kyp.Step{a, b}, "B",
		step("C", "HANK_WINDER", 3, "PTY 2400/768 HIM WINDER SPEED MAX 250 MPM @1KG"),
		step("D", "SPACE_DYEING", 4, "WEAVETEX HANK SPACEDYING"),
		step("E", "COLOR_FIXING", 5, "TEMP. 125 DEGREE CYCLE TIME 45 MINUTE"),
		step("F", "WASHING_SOFTENING", 6, "WASHING"),
		step("G", "HIDRO_EXTRACT", 7, "WITH JAITEX HIDRO EXTRACTION"),
		step("H", "DRYING", 8, "WITH JAITEX HANK DRYER"),
		step("I", "HANK_TO_CONE", 9, "PTY 2400/768 HIM AMX SPEED 250 MPM"),
	)
	return kyp.Content{
		Header:    kyp.Header{ClassificationCode: "HANK_SPACEDYED", DevelopmentDate: "2026-09-04", ProductDescription: "PTH 2400 VELOURA", CustomerName: "INTESA"},
		Materials: ms, Steps: steps, Packing: packing("", "2.0"),
	}
}
