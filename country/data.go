// SPDX-License-Identifier: AGPL-3.0-only
// Copyright (C) 2026 D-Modem Authors

// Code made from core/homolog_data.cpp and dsp/tones.cpp of the C++
// modem. Change those tables, then make this file again.

package country

// The parameters of the countries. Several countries share one record.
var (
	pAustralia      = &Params{DialPause: 2, HookFlash: 9, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 35, BusyOnMax: 39, BusyOffMin: 35, BusyOffMax: 39, BusyCycles: 4, BufferLength: 666}
	pAustria        = &Params{DialPause: 4, HookFlash: 9, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 8, DialToneFilter: 6, DialToneThreshold: 45, BusyCycles: 2, BufferLength: 666}
	pBelgium        = &Params{DialPause: 4, HookFlash: 12, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 7, DialToneFilter: 4, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pBrazil         = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 255, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyOnMin: 18, BusyOnMax: 80, BusyOffMin: 18, BusyOffMax: 80, BusyCycles: 4, BufferLength: 666}
	pBrunei         = &Params{DialPause: 2, HookFlash: 60, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 42, BusyOnMax: 80, BusyOffMin: 42, BusyOffMax: 80, BusyCycles: 4, BufferLength: 666}
	pBulgaria       = &Params{DialPause: 4, HookFlash: 7, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyCycles: 4, BufferLength: 666}
	pChina          = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pCtr21          = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyCycles: 4, BufferLength: 666}
	pCyprus         = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyOnMin: 42, BusyOnMax: 80, BusyOffMin: 42, BusyOffMax: 80, BusyCycles: 4, BufferLength: 666}
	pCzech_republic = &Params{DialPause: 4, HookFlash: 10, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, CallingTone: 1, DialToneTime: 14, DialToneThreshold: 34, BusyOnMin: 6, BusyOnMax: 42, BusyOffMin: 13, BusyOffMax: 60, BusyCycles: 8, BufferLength: 666}
	pDenmark        = &Params{DialPause: 2, HookFlash: 9, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneThreshold: 38, BusyCycles: 4, BufferLength: 666}
	pEgypt          = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 9, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyCycles: 4, BufferLength: 666}
	pFinland        = &Params{DialPause: 4, HookFlash: 9, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 10, BusyOnMax: 66, BusyOffMin: 10, BusyOffMax: 65, BusyCycles: 4, BufferLength: 666}
	pFrance         = &Params{DialPause: 2, HookFlash: 27, PulseMake: 34, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 16, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 40, BusyOnMax: 63, BusyOffMin: 37, BusyOffMax: 63, BusyCycles: 2, BufferLength: 666}
	pGermany        = &Params{DialPause: 4, HookFlash: 18, PulseMake: 41, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyOnMin: 15, BusyOnMax: 60, BusyOffMin: 35, BusyOffMax: 60, BusyCycles: 4, BufferLength: 666}
	pHong_kong      = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BusyFilter: 6, BufferLength: 666}
	pHungary        = &Params{DialPause: 4, HookFlash: 9, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 8, DialToneFilter: 6, DialToneThreshold: 45, BusyOnMin: 11, BusyOnMax: 60, BusyOffMin: 11, BusyOffMax: 60, BusyCycles: 2, BufferLength: 666}
	pIndia          = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 46, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 65, BusyOnMax: 85, BusyOffMin: 65, BusyOffMax: 85, BusyCycles: 4, BufferLength: 666}
	pIreland        = &Params{DialPause: 4, HookFlash: 7, PulseMake: 34, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 2, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pIsrael         = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 255, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyOnMin: 18, BusyOnMax: 60, BusyOffMin: 18, BusyOffMax: 60, BusyCycles: 4, BufferLength: 666}
	pItaly          = &Params{DialPause: 2, HookFlash: 11, PulseMake: 41, PulseBreak: 65, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 15, DialToneFilter: 4, DialToneThreshold: 40, BusyCycles: 2, BufferLength: 666}
	pJapan          = &Params{DialPause: 2, HookFlash: 50, PulseMake: 34, PulseBreak: 66, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pKorea          = &Params{DialPause: 2, HookFlash: 50, PulseMake: 34, PulseBreak: 66, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BusyFilter: 6, BufferLength: 666}
	pKuwait         = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 255, DialToneTime: 25, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pLebanon        = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyOnMin: 33, BusyOnMax: 48, BusyOffMin: 14, BusyOffMax: 25, BusyCycles: 4, BufferLength: 666}
	pLithuania      = &Params{DialPause: 4, HookFlash: 18, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pMalaysia       = &Params{DialPause: 2, HookFlash: 50, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pMalta          = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyOnMin: 33, BusyOnMax: 60, BusyOffMin: 33, BusyOffMax: 60, BusyCycles: 4, BufferLength: 666}
	pMexico         = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 46, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pMorocco        = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyCycles: 4, BufferLength: 666}
	pNetherlands    = &Params{DialPause: 2, HookFlash: 11, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 15, DialToneFilter: 7, DialToneThreshold: 32, BusyCycles: 4, BufferLength: 666}
	pNew_zealand    = &Params{DialPause: 4, HookFlash: 70, PulseMake: 33, PulseBreak: 67, PulsePattern: 3, PulseGap: 80, DTMFHighLevel: 7, DTMFLevelDiff: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pNorway         = &Params{DialPause: 4, HookFlash: 10, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 15, DialToneThreshold: 39, BusyOnMin: 10, BusyOnMax: 66, BusyOffMin: 10, BusyOffMax: 65, BusyCycles: 2, BufferLength: 666}
	pOman           = &Params{DialPause: 2, HookFlash: 9, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pPoland         = &Params{DialPause: 4, HookFlash: 9, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 8, DialToneFilter: 5, DialToneThreshold: 45, BusyOnMin: 11, BusyOnMax: 60, BusyOffMin: 11, BusyOffMax: 60, BusyCycles: 2, BufferLength: 666}
	pPortugal       = &Params{DialPause: 2, HookFlash: 20, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, ABCDPermitted: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 3, DialToneThreshold: 35, BusyCycles: 4, BufferLength: 666}
	pRomania        = &Params{DialPause: 4, HookFlash: 18, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 7, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyOnMin: 12, BusyOnMax: 22, BusyOffMin: 12, BusyOffMax: 22, BusyCycles: 4, BufferLength: 666}
	pRussia         = &Params{DialPause: 2, HookFlash: 9, PulseMake: 38, PulseBreak: 62, PulsePattern: 1, PulseGap: 50, DTMFHighLevel: 4, DTMFLevelDiff: 3, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 34, BusyOnMax: 46, BusyOffMin: 34, BusyOffMax: 46, BusyCycles: 4, BufferLength: 666}
	pSingapore      = &Params{DialPause: 2, HookFlash: 9, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 7, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 72, BusyOnMax: 78, BusyOffMin: 72, BusyOffMax: 78, BusyCycles: 4, BufferLength: 666}
	pSlovakia       = &Params{DialPause: 4, HookFlash: 10, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 85, DTMFHighLevel: 7, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pSlovenia       = &Params{DialPause: 4, HookFlash: 18, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 7, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyCycles: 4, BufferLength: 666}
	pSouthafrica    = &Params{DialPause: 4, HookFlash: 7, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 9, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyOnMin: 42, BusyOnMax: 80, BusyOffMin: 42, BusyOffMax: 80, BusyCycles: 4, BufferLength: 666}
	pSpain          = &Params{DialPause: 5, HookFlash: 10, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 12, DialToneFilter: 5, DialToneThreshold: 41, BusyOnMin: 5, BusyOnMax: 60, BusyOffMin: 5, BusyOffMax: 60, BusyCycles: 4, BufferLength: 666}
	pSweden         = &Params{DialPause: 4, HookFlash: 9, PulseMake: 40, PulseBreak: 60, PulsePattern: 2, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 15, DialToneThreshold: 31, BusyOnMin: 20, BusyOnMax: 30, BusyOffMin: 20, BusyOffMax: 85, BusyCycles: 4, BufferLength: 666}
	pSwitzerland    = &Params{DialPause: 4, HookFlash: 12, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, DialModifiers: 1, CommaLimit: 30, DialToneTime: 15, DialToneThreshold: 37, BusyOnMin: 8, BusyOnMax: 80, BusyOffMin: 8, BusyOffMax: 80, BusyCycles: 2, BufferLength: 666, NoiseFilter: 1}
	pTaiwan         = &Params{DialPause: 2, HookFlash: 50, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 10, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 20, BusyOnMax: 60, BusyOffMin: 20, BusyOffMax: 60, BusyCycles: 4, BusyFilter: 6, BufferLength: 300}
	pThailand       = &Params{DialPause: 2, HookFlash: 9, PulseMake: 40, PulseBreak: 60, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 35, BusyCycles: 4, BufferLength: 666}
	pUae            = &Params{DialPause: 4, HookFlash: 7, PulseMake: 33, PulseBreak: 67, PulsePattern: 1, PulseGap: 21, DTMFHighLevel: 7, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 2, DialToneFilter: 3, DialToneThreshold: 45, BusyCycles: 4, BufferLength: 666}
	pUk             = &Params{DialPause: 4, HookFlash: 7, PulseMake: 34, PulseBreak: 72, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 8, DTMFLevelDiff: 2, CommaLimit: 30, DialToneTime: 25, DialToneFilter: 1, DialToneThreshold: 43, BusyOnMin: 35, BusyOnMax: 39, BusyOffMin: 35, BusyOffMax: 39, BusyCycles: 4, BufferLength: 666}
	pUsa            = &Params{DialPause: 2, HookFlash: 50, PulseMake: 36, PulseBreak: 64, PulsePattern: 1, PulseGap: 80, DTMFHighLevel: 6, DTMFLevelDiff: 2, CommaLimit: 255, DialToneTime: 25, DialToneFilter: 5, DialToneThreshold: 43, BusyOnMin: 18, BusyOnMax: 60, BusyOffMin: 18, BusyOffMax: 60, BusyCycles: 4, BusyFilter: 6, BufferLength: 666}
)

// Sets are the countries in the order of their names (+GCI=?).
var Sets = []Set{
	{0x02, "ALGERIA", pFrance},
	{0x07, "ARGENTINA", pUsa},
	{0x09, "AUSTRALIA", pAustralia},
	{0x0a, "AUSTRIA", pAustria},
	{0x0c, "BAHREIN", pUsa},
	{0x0f, "BELGIUM", pBelgium},
	{0x16, "BRAZIL", pBrazil},
	{0x1a, "BRUNEI", pBrunei},
	{0x1b, "BULGARIA", pBulgaria},
	{0x20, "CANADA", pUsa},
	{0x25, "CHILE", pUsa},
	{0x26, "CHINA", pChina},
	{0x100, "CTR21EUROPE", pCtr21},
	{0x2d, "CYPRUS", pCyprus},
	{0x2e, "CZECH_REPUBLIC", pCzech_republic},
	{0x31, "DENMARK", pDenmark},
	{0x36, "EGYPT", pEgypt},
	{0x101, "ESTONIA", pCtr21},
	{0x3c, "FINLAND", pFinland},
	{0x3d, "FRANCE", pFrance},
	{0x42, "GERMANY", pGermany},
	{0x46, "GREECE", pCtr21},
	{0x50, "HONG_KONG", pHong_kong},
	{0x51, "HUNGARY", pHungary},
	{0x52, "ICELAND", pCtr21},
	{0x53, "INDIA", pIndia},
	{0x54, "INDONESIA", pChina},
	{0x57, "IRELAND", pIreland},
	{0x58, "ISRAEL", pIsrael},
	{0x59, "ITALY", pItaly},
	{0x00, "JAPAN", pJapan},
	{0x5e, "JORDAN", pCyprus},
	{0x61, "KOREA", pKorea},
	{0x62, "KUWAIT", pKuwait},
	{0x103, "LATVIA", pBulgaria},
	{0x64, "LEBANON", pLebanon},
	{0x104, "LITHUANIA", pLithuania},
	{0x69, "LUXEMBOURG", pCtr21},
	{0x6c, "MALAYSIA", pMalaysia},
	{0x70, "MALTA", pMalta},
	{0x73, "MEXICO", pMexico},
	{0x77, "MOROCCO", pMorocco},
	{0x7b, "NETHERLANDS", pNetherlands},
	{0x7e, "NEW_ZEALAND", pNew_zealand},
	{0x82, "NORWAY", pNorway},
	{0x83, "OMAN", pOman},
	{0x84, "PAKISTAN", pMexico},
	{0x88, "PERU", pUsa},
	{0x89, "PHILIPPINES", pMexico},
	{0x8a, "POLAND", pPoland},
	{0x8b, "PORTUGAL", pPortugal},
	{0x8e, "ROMANIA", pRomania},
	{0xb8, "RUSSIA", pRussia},
	{0x98, "SAUDIARABIA", pUsa},
	{0x9c, "SINGAPORE", pSingapore},
	{0xc5, "SLOVAKIA", pSlovakia},
	{0xc6, "SLOVENIA", pSlovenia},
	{0x9f, "SOUTHAFRICA", pSouthafrica},
	{0x107, "SOUTHKOREA", pUsa},
	{0xa0, "SPAIN", pSpain},
	{0xa1, "SRILANKA", pSingapore},
	{0xa5, "SWEDEN", pSweden},
	{0xa6, "SWITZERLAND", pSwitzerland},
	{0x108, "TAIWAN", pTaiwan},
	{0xa9, "THAILAND", pThailand},
	{0xad, "TUNISIA", pFrance},
	{0xae, "TURKEY", pCtr21},
	{0xb3, "UAE", pUae},
	{0xb4, "UK", pUk},
	{0xb7, "URUGUAY", pUsa},
	{0xb5, "USA", pUsa},
	{0xbc, "VIETNAM", pMexico},
}

// toneTable are the tones of the countries, from the ITU's list of the
// tones of national networks (after E.180).
var toneTable = []Tones{
	{"ALBANIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"ALGERIA", Tone{F1: 425, Cadence: []float32{1.5, 3.5}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"ANDORRA", Tone{F1: 425, Cadence: []float32{1.5, 3.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2, 0.2, 0.2, 0.2, 0.2}}},
	{"ANGOLA", Tone{F1: 400, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"ANGUILLA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"ANTIGUA_AND_BARBUDA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"ARGENTINE_REPUBLIC", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.3, 0.2}}, Tone{F1: 425, Cadence: []float32{0.3, 0.4}}},
	{"ARUBA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"ASCENSION", Tone{F1: 400, F2: 450, Cadence: []float32{0.384, 0.192, 0.384, 2.016}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 400, Cadence: []float32{0.384, 0.384}}, Tone{F1: 400}},
	{"AUSTRALIA", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400, F2: 425}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"AUSTRIA", Tone{F1: 420, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 420}, Tone{F1: 420, Cadence: []float32{0.4, 0.4}}, Tone{F1: 420, Cadence: []float32{0.2, 0.2}}},
	{"BAHAMAS", Tone{F1: 480, Cadence: []float32{2.0, 4.0}}, 25, Tone{F1: 480}, Tone{F1: 480, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, Cadence: []float32{0.25, 0.2}}},
	{"BAHRAIN", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.4, 0.35, 0.225, 0.525}}},
	{"BANGLADESH", Tone{F1: 450, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.2, 0.3, 0.7, 0.8}}, Tone{F1: 450, Cadence: []float32{0.25, 0.25}}},
	{"BARBADOS", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"BELARUS", Tone{F1: 425, Cadence: []float32{0.8, 3.2}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}},
	{"BELGIUM", Tone{F1: 425, Cadence: []float32{1.0, 3.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.167, 0.167}}},
	{"BENIN", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"BERMUDA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"BHUTAN", Tone{F1: 400, Mod: 25.0, Cadence: []float32{0.4, 0.2, 0.4, 2.6}}, 25, Tone{F1: 400, Mod: 25.0}, Tone{F1: 400, Cadence: []float32{0.6, 0.6}}, Tone{F1: 400, Cadence: []float32{0.6, 0.6}}},
	{"BOSNIA_AND_HERZEGOVINA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.3, 0.7, 0.8}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"BOTSWANA", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 425, Cadence: []float32{0.38, 0.38}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"BRAZIL", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"BRITISH_VIRGIN_ISLANDS", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"BRUNEI_DARUSSALAM", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 0.2}}, 25, Tone{F1: 400, Mod: 50.0}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}},
	{"BULGARIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"BURKINA_FASO", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"BURUNDI", Tone{F1: 425, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"CAMBODIA", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"CAMEROON", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.25, 0.25}}},
	{"CANADA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"CAYMAN_ISLANDS", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"CENTRAL_AFRICAN_REPUBLIC", Tone{F1: 425, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"CHAD", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"CHANNEL_ISLANDS_GUERNSEY", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.25, 0.52}}},
	{"CHANNEL_ISLANDS_JERSEY", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.225, 0.525}}},
	{"CHILE", Tone{F1: 400, Cadence: []float32{1.0, 3.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.2, 0.2}}},
	{"CHINA", Tone{F1: 450, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.35, 0.35}}, Tone{F1: 450, Cadence: []float32{0.7, 0.7}}},
	{"COLOMBIA", Tone{F1: 425, Cadence: []float32{1.0, 4.5}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.1, 0.25, 0.35, 0.25, 0.65, 0.25}}},
	{"COMOROS", Tone{F1: 440, Cadence: []float32{1.71, 0.05}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"COOK_ISLANDS", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"COSTA_RICA", Tone{F1: 450, Cadence: []float32{1.2, 4.9}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.33, 0.33}}, Tone{F1: 450, Cadence: []float32{0.33, 0.33}}},
	{"COTE_DIVOIRE", Tone{F1: 425, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"CROATIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.3, 0.7, 0.8}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"CUBA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"CYPRUS", Tone{F1: 425, Cadence: []float32{1.5, 3.0}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"CZECH_REPUBLIC", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.33, 0.33, 0.66, 0.66}}, Tone{F1: 425, Cadence: []float32{0.33, 0.33}}, Tone{F1: 425, Cadence: []float32{0.165, 0.165}}},
	{"DEMOCRATIC_REPUBLIC_OF_THE_CONGO", Tone{F1: 450, Cadence: []float32{2.0, 4.0}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.5, 0.5}}, Tone{F1: 450, Cadence: []float32{0.5, 0.5}}},
	{"DENMARK", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"DIEGO_GARCIA", Tone{F1: 440, F2: 480, Cadence: []float32{1.0, 3.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 440, F2: 480, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, F2: 480, Cadence: []float32{0.5, 0.5}}},
	{"DJIBOUTI", Tone{F1: 425, Cadence: []float32{1.5, 3.5}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"DOMINICA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"DOMINICAN_REPUBLIC", Tone{F1: 400, Cadence: []float32{0.4, 0.2, 0.4, 2.2}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.8, 0.8}}, Tone{F1: 400, Cadence: []float32{0.8, 0.8}}},
	{"ECUADOR", Tone{F1: 425, Cadence: []float32{1.2, 4.65}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.33, 0.33}}, Tone{F1: 425, Cadence: []float32{0.33, 0.33}}},
	{"EGYPT", Tone{F1: 425, Mod: 50.0, Cadence: []float32{2.0, 1.0}}, 25, Tone{F1: 425, Mod: 50.0}, Tone{F1: 425, Mod: 50.0, Cadence: []float32{1.0, 4.0}}, Tone{F1: 450, Cadence: []float32{0.5, 0.5}}},
	{"EL_SALVADOR", Tone{F1: 425, Cadence: []float32{1.2, 4.6}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.32, 0.32}}, Tone{F1: 425, Cadence: []float32{0.32, 0.32}}},
	{"ESTONIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"ETHIOPIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}},
	{"FALKLAND_ISLANDS", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.255, 0.525}}},
	{"FAROE_ISLANDS", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"FIJI", Tone{F1: 425, Mod: 25.0, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400, F2: 450}, Tone{F1: 425, Cadence: []float32{0.75, 0.75}}, Tone{F1: 425, Cadence: []float32{0.37, 0.37, 0.37, 0.37}}},
	{"FINLAND", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"FRANCE", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"FRENCH_DEPARTMENTS_AND_TERRITORIES_IN_THE_INDIAN_OCEAN", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"FRENCH_GUIANA", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"FRENCH_POLYNESIA", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"GABONESE_REPUBLIC", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"GAMBIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"GEORGIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{1.0, 3.0}}, Tone{F1: 425, Cadence: []float32{1.0, 1.0}}},
	{"GERMANY", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.48, 0.48}}, Tone{F1: 425, Cadence: []float32{0.24, 0.24}}},
	{"GHANA", Tone{F1: 400, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"GIBRALTAR", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 400}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.225, 0.525}}},
	{"GREECE", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.3, 0.7, 0.8}}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}, Tone{F1: 425, Cadence: []float32{0.15, 0.15}}},
	{"GREENLAND", Tone{F1: 445, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 445}, Tone{F1: 445, Cadence: []float32{0.25, 0.25}}, Tone{F1: 445, Cadence: []float32{0.25, 0.25}}},
	{"GRENADA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 440, F2: 480}, Tone{F1: 460, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 460, F2: 620, Cadence: []float32{0.5, 0.5}}},
	{"GUADELOUPE", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"GUINEA", Tone{F1: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.2, 0.2}}, Tone{F1: 450, Cadence: []float32{0.2, 0.2}}},
	{"GUYANA", Tone{F1: 425, Cadence: []float32{1.75, 3.25}}, 25, Tone{F1: 360, F2: 400, Cadence: []float32{1.3, 0.3, 0.2, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"HONDURAS", Tone{F1: 440, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.25, 0.25}}},
	{"HONG_KONG_CHINA", Tone{F1: 440, F2: 480, Cadence: []float32{0.4, 0.2, 0.4, 3.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"HUNGARY", Tone{F1: 425, Cadence: []float32{1.25, 3.75}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}},
	{"ICELAND", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"INDIA", Tone{F1: 400, Mod: 25.0, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400, Mod: 25.0}, Tone{F1: 400, Cadence: []float32{0.75, 0.75}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"INDONESIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"IRAN", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"IRELAND", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"ISRAEL", Tone{F1: 400, Cadence: []float32{1.0, 3.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"ITALY", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.2, 0.6, 1.0}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"JAMAICA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"JAPAN", Tone{F1: 400, Mod: 15.0, Cadence: []float32{1.0, 2.0}}, 16, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"JORDAN", Tone{F1: 420, Mod: 40.0, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 420, Mod: 40.0}, Tone{F1: 420, Mod: 40.0, Cadence: []float32{0.5, 0.5}}, Tone{F1: 420, Mod: 40.0, Cadence: []float32{0.25, 0.25}}},
	{"KENYA", Tone{F1: 425, Cadence: []float32{0.67, 3.0, 1.5, 5.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.2, 0.6, 0.2, 0.6}}, Tone{F1: 425, Cadence: []float32{0.2, 0.6}}},
	{"KIRIBATI", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"KOREA", Tone{F1: 440, F2: 480, Cadence: []float32{1.0, 2.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.3, 0.2}}},
	{"KUWAIT", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"KYRGYZ_REPUBLIC", Tone{F1: 425, Cadence: []float32{0.8, 3.2}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"LAO_PEOPLES_DEMOCRATIC_REPUBLIC", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{1.0, 1.0}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"LATVIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}, Tone{F1: 425, Cadence: []float32{0.15, 0.15}}},
	{"LEBANON", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.24, 0.24}}},
	{"LESOTHO", Tone{F1: 400, F2: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{1.0, 1.0}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"LIBERIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"LIECHTENSTEIN", Tone{F1: 420, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 420}, Tone{F1: 425, Cadence: []float32{0.3, 0.3}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"LITHUANIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.35, 0.35}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"LUXEMBOURG", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.48, 0.48}}, Tone{F1: 425, Cadence: []float32{0.24, 0.24}}},
	{"MACAO_CHINA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"MADAGASCAR", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"MALAWI", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"MALAYSIA", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.25}}},
	{"MALDIVES", Tone{F1: 400, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"MALI", Tone{F1: 425, Cadence: []float32{1.5, 3.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"MALTA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.2, 0.6, 1.0}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"MARTINIQUE", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"MAURITANIA", Tone{F1: 425, Cadence: []float32{1.5, 3.5}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"MAURITIUS", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.75, 0.75}}, Tone{F1: 425, Cadence: []float32{0.75, 0.75}}},
	{"MAYOTTE", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"MEXICO", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"MOLDOVA", Tone{F1: 425, Cadence: []float32{0.8, 3.2}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.35, 0.35}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"MONACO", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"MONTSERRAT", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"MOROCCO", Tone{F1: 425, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"MOZAMBIQUE", Tone{F1: 400, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"MYANMAR", Tone{F1: 400, Cadence: []float32{2.0, 4.0}}, 25, Tone{F1: 400, F2: 450}, Tone{F1: 450, Cadence: []float32{0.25, 0.25}}, Tone{F1: 480, Cadence: []float32{0.5, 0.5}}},
	{"NAMIBIA", Tone{F1: 400, Mod: 33.0, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400, Mod: 33.0}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"NAURU", Tone{F1: 400, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"NEPAL", Tone{F1: 425, Cadence: []float32{1.1, 3.1}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.175, 0.175}}},
	{"NETHERLANDS", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"NEW_CALEDONIA", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"NEW_ZEALAND", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"NIGER", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"NIGERIA", Tone{F1: 400, Cadence: []float32{2.0, 4.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"NORWAY", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"OMAN", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"PAKISTAN", Tone{F1: 400, Cadence: []float32{1.0, 2.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"PANAMA", Tone{F1: 425, Cadence: []float32{1.2, 4.65}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.32, 0.32}}, Tone{F1: 425, Cadence: []float32{0.32, 0.32}}},
	{"PAPUA_NEW_GUINEA", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"PARAGUAY", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"PERU", Tone{F1: 425, Cadence: []float32{0.15, 0.3}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2, 0.2, 0.2, 0.2, 0.6}}},
	{"PHILIPPINES", Tone{F1: 425, F2: 480, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"POLAND", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"PORTUGAL", Tone{F1: 425, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"QATAR", Tone{F1: 400, F2: 450, Cadence: []float32{0.38, 0.25, 0.38, 2.0}}, 25, Tone{F1: 350, F2: 440}, Tone{F1: 400, F2: 450, Cadence: []float32{0.8, 0.8}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.22, 0.52}}},
	{"ROMANIA", Tone{F1: 450, Mod: 25.0, Cadence: []float32{1.85, 4.15}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.15, 0.18}}, Tone{F1: 450, Cadence: []float32{0.15, 0.18}}},
	{"RUSSIAN_FEDERATION", Tone{F1: 425, Cadence: []float32{0.8, 3.2}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}},
	{"RWANDA", Tone{F1: 440, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"SAINT_HELENA", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 350, F2: 400}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35}}},
	{"SAINT_KITTS_AND_NEVIS", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"SAINT_LUCIA", Tone{F1: 425, Cadence: []float32{0.375, 0.25, 0.375, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"SAINT_PIERRE_AND_MIQUELON", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"SAINT_VINCENT_AND_THE_GRENADINES", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 450}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.225, 0.525}}},
	{"SAMOA", Tone{F1: 425, Mod: 25.0, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 425, Mod: 25.0}, Tone{F1: 425, Mod: 25.0, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Mod: 25.0, Cadence: []float32{0.375, 0.375}}},
	{"SAN_MARINO", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.6, 1.0, 0.2, 0.2}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"SAO_TOME_AND_PRINCIPE", Tone{F1: 400, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 425}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.2, 0.2}}},
	{"SAUDI_ARABIA", Tone{F1: 425, Cadence: []float32{1.2, 4.6}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"SENEGAL", Tone{F1: 400, Cadence: []float32{1.7, 3.3}}, 25, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"SERBIA", Tone{F1: 450, Mod: 25.0, Cadence: []float32{1.0, 9.0}}, 25, Tone{F1: 425, Cadence: []float32{0.7, 0.8, 0.2, 0.3}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"SEYCHELLES", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 440}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.225, 0.525}}},
	{"SIERRA_LEONE", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"SINGAPORE", Tone{F1: 425, Mod: 24.0, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.75, 0.75}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"SLOVAK_REPUBLIC", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.33, 0.33, 0.66, 0.66}}, Tone{F1: 425, Cadence: []float32{0.33, 0.33}}, Tone{F1: 425, Cadence: []float32{0.165, 0.165}}},
	{"SLOVENIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.3, 0.7, 0.8}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"SOLOMON_ISLANDS", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.1, 0.1}}},
	{"SOUTH_AFRICA", Tone{F1: 400, Mod: 33.0, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 400, Mod: 33.0}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.25, 0.25}}},
	{"SPAIN", Tone{F1: 425, Cadence: []float32{1.5, 3.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2, 0.2, 0.2, 0.2, 0.6}}},
	{"SRI_LANKA", Tone{F1: 425, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.75, 0.75}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"SUDAN", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{1.0, 1.0}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"SURINAME", Tone{F1: 425, Cadence: []float32{1.0, 1.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"SWAZILAND", Tone{F1: 400, Cadence: []float32{0.4, 0.2, 0.4, 4.0}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"SWEDEN", Tone{F1: 425, Cadence: []float32{1.0, 5.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.25, 0.75}}},
	{"SWITZERLAND", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"SYRIAN_ARAB_REPUBLIC", Tone{F1: 400, Cadence: []float32{1.0, 0.5}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.5, 0.5}}, Tone{F1: 450, Cadence: []float32{0.25, 0.25}}},
	{"TAJIKISTAN", Tone{F1: 425, Cadence: []float32{0.8, 3.2}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}},
	{"TANZANIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{1.0, 1.0}}, Tone{F1: 425, Cadence: []float32{0.375, 0.375}}},
	{"THAILAND", Tone{F1: 400, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 400, Mod: 50.0}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.3, 0.3}}},
	{"THE_FORMER_YUGOSLAV_REPUBLIC_OF_MACEDONIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425, Cadence: []float32{0.2, 0.3, 0.7, 0.8}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.2, 0.2}}},
	{"TOKELAU", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2}}, 25, Tone{F1: 400}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}, Tone{F1: 400, Cadence: []float32{0.5, 0.5}}},
	{"TRINIDAD_AND_TOBAGO", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.3, 0.2}}},
	{"TUNISIA", Tone{F1: 425, Cadence: []float32{1.2, 4.65}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}, Tone{F1: 425, Cadence: []float32{0.167, 0.167}}},
	{"TURKEY", Tone{F1: 450, Cadence: []float32{2.0, 4.0}}, 25, Tone{F1: 450}, Tone{F1: 450, Cadence: []float32{0.5, 0.5}}, Tone{F1: 450, Cadence: []float32{0.2, 0.2, 0.2, 0.2, 0.2, 0.2, 0.6, 0.2}}},
	{"TURKMENISTAN", Tone{F1: 425, Cadence: []float32{0.4, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}, Tone{F1: 425, Cadence: []float32{0.4, 0.4}}},
	{"TURKS_AND_CAICOS_ISLANDS", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.25, 0.25}}},
	{"TUVALU", Tone{F1: 425, Cadence: []float32{1.0, 0.5, 1.0, 10.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"UGANDA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"UNITED_ARAB_EMIRATES", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 440}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.225, 0.525}}},
	{"UNITED_KINGDOM_OF_GREAT_BRITAIN_AND_NORTHERN_IRELAND", Tone{F1: 400, F2: 450, Cadence: []float32{0.4, 0.2, 0.4, 2.0}}, 25, Tone{F1: 350, F2: 440}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 400, Cadence: []float32{0.4, 0.35, 0.225, 0.525}}},
	{"UNITED_STATES_OF_AMERICA", Tone{F1: 440, F2: 480, Cadence: []float32{2.0, 4.0}}, 20, Tone{F1: 350, F2: 440}, Tone{F1: 480, F2: 620, Cadence: []float32{0.5, 0.5}}, Tone{F1: 480, F2: 620, Cadence: []float32{0.3, 0.2}}},
	{"URUGUAY", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"VANUATU", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}},
	{"VENEZUELA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"WALLIS_AND_FUTUNA", Tone{F1: 440, Cadence: []float32{1.5, 3.5}}, 50, Tone{F1: 440}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}, Tone{F1: 440, Cadence: []float32{0.5, 0.5}}},
	{"YEMEN", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"ZAMBIA", Tone{F1: 425, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 425, Cadence: []float32{0.5, 0.5}}, Tone{F1: 425, Cadence: []float32{0.25, 0.25}}},
	{"ZIMBABWE", Tone{F1: 450, Cadence: []float32{1.0, 4.0}}, 25, Tone{F1: 425}, Tone{F1: 400, Cadence: []float32{0.375, 0.375}}, Tone{F1: 425, Cadence: []float32{0.167, 0.167}}},
}

// toneAliases are other names of the countries of toneTable.
var toneAliases = map[string]string{
	"ARGENTINA":      "ARGENTINE_REPUBLIC",
	"BRUNEI":         "BRUNEI_DARUSSALAM",
	"CZECHIA":        "CZECH_REPUBLIC",
	"DR_CONGO":       "DEMOCRATIC_REPUBLIC_OF_THE_CONGO",
	"GABON":          "GABONESE_REPUBLIC",
	"GB":             "UNITED_KINGDOM_OF_GREAT_BRITAIN_AND_NORTHERN_IRELAND",
	"HONGKONG":       "HONG_KONG_CHINA",
	"HONG_KONG":      "HONG_KONG_CHINA",
	"KYRGYZSTAN":     "KYRGYZ_REPUBLIC",
	"LAOS":           "LAO_PEOPLES_DEMOCRATIC_REPUBLIC",
	"MACAO":          "MACAO_CHINA",
	"MACAU":          "MACAO_CHINA",
	"MACEDONIA":      "THE_FORMER_YUGOSLAV_REPUBLIC_OF_MACEDONIA",
	"RUSSIA":         "RUSSIAN_FEDERATION",
	"SAUDIARABIA":    "SAUDI_ARABIA",
	"SLOVAKIA":       "SLOVAK_REPUBLIC",
	"SOUTHAFRICA":    "SOUTH_AFRICA",
	"SOUTHKOREA":     "KOREA",
	"SOUTH_KOREA":    "KOREA",
	"SRILANKA":       "SRI_LANKA",
	"SYRIA":          "SYRIAN_ARAB_REPUBLIC",
	"UAE":            "UNITED_ARAB_EMIRATES",
	"UK":             "UNITED_KINGDOM_OF_GREAT_BRITAIN_AND_NORTHERN_IRELAND",
	"UNITED_KINGDOM": "UNITED_KINGDOM_OF_GREAT_BRITAIN_AND_NORTHERN_IRELAND",
	"UNITED_STATES":  "UNITED_STATES_OF_AMERICA",
	"US":             "UNITED_STATES_OF_AMERICA",
	"USA":            "UNITED_STATES_OF_AMERICA",
}
