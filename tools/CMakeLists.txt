# SPDX-License-Identifier: AGPL-3.0-only
# Copyright (C) 2026 D-Modem Authors
#
# The C and C++ test tools of dmodem-go. They use the C++ modem of a
# D-Modem checkout, so that the Go modem can be compared with it:
#
#   golden           writes testdata/golden.txt from the C++ blocks
#   link-golden      writes testdata/v42bis.txt, mnp5.txt, mnp7.txt, v44.txt and zstd.txt
#                    from the C++ V.42bis and MNP 5
#   g729-golden      writes testdata/g729.txt from the C++ G.729 Annex A
#                    and B
#   pcm-golden       writes testdata/pcm_golden.txt from the C++ blocks of
#                    the PCM modes (K56flex, V.91, x2)
#   dmodem-cpppeer   the C++ modem on raw samples, for the interop tests
#   dmodem-hdxpeer   the C++ half-duplex V.34 modem on raw samples
#   dmodem-faxpeer   the C++ fax machine on raw samples, for the fax
#                    interop tests
#   dmodem-jbig2peer the C++ JBIG2 encoder, for the JBIG2 interop tests
#
#   cmake -S tools -B build/tools -DDMODEM_SOURCE=/path/to/D-Modem
#   cmake --build build/tools
cmake_minimum_required(VERSION 3.20)
project(dmodem_go_tools C CXX)

set(DMODEM_SOURCE "" CACHE PATH "A checkout of D-Modem")
if(NOT EXISTS "${DMODEM_SOURCE}/CMakeLists.txt")
	message(FATAL_ERROR "Set DMODEM_SOURCE to a checkout of D-Modem")
endif()

# golden: the DSP blocks of the C++ modem (with the QAM blocks), compiled with no fused
# multiply-add so that the float results are those of the Go port
add_executable(golden golden/golden.cpp ${DMODEM_SOURCE}/dsp/dsp_util.cpp
	${DMODEM_SOURCE}/dsp/qam.cpp ${DMODEM_SOURCE}/dsp/qam_tables.cpp
	${DMODEM_SOURCE}/dsp/fax_modems.cpp ${DMODEM_SOURCE}/dsp/dp_fsk.cpp
	${DMODEM_SOURCE}/dsp/t4.cpp ${DMODEM_SOURCE}/dsp/v34_tables.cpp
	${DMODEM_SOURCE}/dsp/v34_data.cpp ${DMODEM_SOURCE}/dsp/vfc_data.cpp
	${DMODEM_SOURCE}/dsp/v34_modem.cpp ${DMODEM_SOURCE}/dsp/dp_v34.cpp
	${DMODEM_SOURCE}/dsp/v34_cc.cpp ${DMODEM_SOURCE}/dsp/v90.cpp)
target_compile_features(golden PRIVATE cxx_std_20)
target_compile_options(golden PRIVATE -O1 -ffp-contract=off -ffunction-sections
	-fdata-sections)
# dp_fsk.cpp has the FSK blocks of V.21 and the FSK data pump, which
# needs the modem core: the linker drops the pump. dp_v34.cpp has the
# V.34 echo canceller (V34Echo), and the V.34 pump that it drops too
target_link_options(golden PRIVATE -Wl,--gc-sections)
target_include_directories(golden PRIVATE ${DMODEM_SOURCE}/dsp
	${DMODEM_SOURCE}/include ${DMODEM_SOURCE}/core)

# link-golden: the V.42bis, MNP 5, MNP 7, V.44 and zstd encoders of the C++
# modem
add_executable(link-golden golden/link_golden.cpp
	${DMODEM_SOURCE}/link/v42bis.cpp ${DMODEM_SOURCE}/link/mnp5.cpp ${DMODEM_SOURCE}/link/mnp7.cpp
	${DMODEM_SOURCE}/link/v44.cpp ${DMODEM_SOURCE}/link/zstd_codec.cpp
	${DMODEM_SOURCE}/link/zstd_dict.cpp ${DMODEM_SOURCE}/link/v44_preset.cpp)
target_compile_features(link-golden PRIVATE cxx_std_20)
target_include_directories(link-golden PRIVATE ${DMODEM_SOURCE}/link
	${DMODEM_SOURCE}/include)

# g729-golden: the G.729 Annex A and B codec of the C++ modem
add_executable(g729-golden golden/g729_golden.cpp
	${DMODEM_SOURCE}/link/g729a_common.cpp ${DMODEM_SOURCE}/link/g729a_dec.cpp
	${DMODEM_SOURCE}/link/g729a_enc.cpp ${DMODEM_SOURCE}/link/g729a_tab.cpp
	${DMODEM_SOURCE}/link/g729b.cpp)
target_compile_features(g729-golden PRIVATE cxx_std_20)
target_include_directories(g729-golden PRIVATE ${DMODEM_SOURCE}/link
	${DMODEM_SOURCE}/include)

# dmodem-cpppeer: libdmodem of D-Modem, only the parts it needs
set(DMODEM_DMODEMD OFF CACHE BOOL "" FORCE)
set(DMODEM_TESTS OFF CACHE BOOL "" FORCE)
set(DMODEM_ARI OFF CACHE BOOL "" FORCE)
set(DMODEM_EMBED OFF CACHE BOOL "" FORCE)
add_subdirectory(${DMODEM_SOURCE} dmodem EXCLUDE_FROM_ALL)
add_executable(dmodem-cpppeer cpppeer/cpppeer.c)
target_link_libraries(dmodem-cpppeer PRIVATE dmodem)

# dmodem-faxpeer: the C++ T.30 fax machine on raw samples, for the fax
# interop tests
add_executable(dmodem-faxpeer faxpeer/faxpeer.cpp common/core_stubs.cpp)
target_compile_features(dmodem-faxpeer PRIVATE cxx_std_20)
target_include_directories(dmodem-faxpeer PRIVATE ${DMODEM_SOURCE}/dsp
	${DMODEM_SOURCE}/include ${DMODEM_SOURCE}/core)
target_link_libraries(dmodem-faxpeer PRIVATE dmodem_dsp dmodem_t30)

# pcm-golden: the blocks of the PCM modes of the C++ modem (K56flex,
# V.91, x2), from its DSP library
add_executable(pcm-golden golden/pcm_golden.cpp common/core_stubs.cpp)
target_compile_features(pcm-golden PRIVATE cxx_std_20)
target_include_directories(pcm-golden PRIVATE ${DMODEM_SOURCE}/dsp
	${DMODEM_SOURCE}/include ${DMODEM_SOURCE}/core)
target_link_libraries(pcm-golden PRIVATE dmodem_dsp)

# dmodem-hdxpeer: the C++ half-duplex V.34 modem on raw samples, for the
# interop tests of V.34 half-duplex
add_executable(dmodem-hdxpeer hdxpeer/hdxpeer.cpp common/core_stubs.cpp)
target_compile_features(dmodem-hdxpeer PRIVATE cxx_std_20)
target_include_directories(dmodem-hdxpeer PRIVATE ${DMODEM_SOURCE}/dsp
	${DMODEM_SOURCE}/include ${DMODEM_SOURCE}/core)
target_link_libraries(dmodem-hdxpeer PRIVATE dmodem_dsp)

# dmodem-jbig2peer: the C++ JBIG2 encoder and recoder, for the interop
# tests of fax/jbig2
add_executable(dmodem-jbig2peer jbig2peer/jbig2peer.cpp common/core_stubs.cpp)
target_compile_features(dmodem-jbig2peer PRIVATE cxx_std_20)
target_include_directories(dmodem-jbig2peer PRIVATE ${DMODEM_SOURCE}/dsp
	${DMODEM_SOURCE}/include ${DMODEM_SOURCE}/core)
target_link_libraries(dmodem-jbig2peer PRIVATE dmodem_dsp dmodem_t30)
