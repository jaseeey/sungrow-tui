package sungrow

// Registers of Sungrow residential hybrid (SH) inverters, numbered from 1 as in Sungrow's protocol document.
// 32-bit values span two registers, low word first. Source:
// https://github.com/mkaiser/Sungrow-SHx-Inverter-Modbus-Home-Assistant/blob/main/modbus_sungrow.yaml

// Input registers.
const (
	regSerial          uint16 = 4990 // ASCII, 10 registers
	regRatedPower      uint16 = 5001 // U16, 0.1 kW
	regTemperature     uint16 = 5008 // S16, 0.1 °C, inside the inverter
	regMPPT1Voltage    uint16 = 5011 // U16, 0.1 V
	regMPPT1Current    uint16 = 5012 // U16, 0.1 A
	regMPPT2Voltage    uint16 = 5013
	regMPPT2Current    uint16 = 5014
	regMPPT3Voltage    uint16 = 5015 // 0xFFFF without a third tracker; on SHxT only readable as part of a block
	regMPPT3Current    uint16 = 5016
	regPVPower         uint16 = 5017  // U32, 1 W
	regBatteryPower    uint16 = 5214  // S32, 1 W, positive when discharging; 13022 has no reliable sign
	regGridFrequency   uint16 = 5242  // U16, 0.01 Hz
	regBatteryCapacity uint16 = 5639  // U16, 0.01 kWh; 13039 is in Ah for some batteries
	regPVToday         uint16 = 13002 // U16, 0.1 kWh, like the other daily counters
	regLoadPower       uint16 = 13008 // S32, 1 W
	regExportPower     uint16 = 13010 // S32, 1 W, negative when importing
	regBatteryVoltage  uint16 = 13020 // U16, 0.1 V
	regBatterySOC      uint16 = 13023 // U16, 0.1 %
	regBatteryHealth   uint16 = 13024 // U16, 0.1 %
	regBatteryTemp     uint16 = 13025 // S16, 0.1 °C
	regDischargeToday  uint16 = 13026
	regInverterPower   uint16 = 13034 // S32, 1 W
	regImportToday     uint16 = 13036
	regChargeToday     uint16 = 13040
	regExportToday     uint16 = 13045
)

// Holding registers.
const (
	regMinSOC          uint16 = 13059 // U16, 0.1 %
	regExportLimit     uint16 = 13074 // U16, 1 W
	regExportLimitMode uint16 = 13087 // 0xAA enabled, 0x55 disabled
	regReservedSOC     uint16 = 13100 // U16, 1 %, kept for backup
)

const exportLimitEnabled uint16 = 0xAA
