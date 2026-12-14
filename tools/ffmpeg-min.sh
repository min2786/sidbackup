#!/bin/bash
# SID Backup 전용 작은 ffmpeg.exe (윈도우 64비트) 를 리눅스에서 만든다.
# 쓰는 것만 넣는다: FFV1, 무손실 H.264 RGB(x264), JPEG XL(libjxl), PNG, MKV.
# 예전 버전이 만든 압축 파일도 이 구성으로 모두 되돌릴 수 있다.
# 필요: mingw-w64(posix), cmake, ninja, nasm, git, pkg-config
set -eo pipefail
OUT=${1:-$PWD/ffmpeg-min}
EXT=${2:-}   # ext: TIFF, TGA 를 더한 확장 코덱
W=${WORK:-/tmp/ffmin$EXT}
P=$W/prefix
H=x86_64-w64-mingw32
CC=$H-gcc-posix
CXX=$H-g++-posix
J=$(nproc)
mkdir -p "$W" "$P" "$OUT"
cd "$W"
get() { [ -d "$2" ] || git clone -q --depth 1 ${3:+-b $3} "$1" "$2"; }
get https://github.com/google/brotli brotli v1.1.0
get https://github.com/google/highway highway 1.2.0
get https://github.com/libjxl/libjxl libjxl v0.11.1
get https://code.videolan.org/videolan/x264.git x264 stable || get https://github.com/mirror/x264 x264 stable
get https://github.com/FFmpeg/FFmpeg ffmpeg release/7.1
get https://github.com/madler/zlib zlib v1.3.1
(cd libjxl && git submodule update -q --init --depth 1 third_party/skcms)

cat > tc.cmake <<E
set(CMAKE_SYSTEM_NAME Windows)
set(CMAKE_C_COMPILER $CC)
set(CMAKE_CXX_COMPILER $CXX)
set(CMAKE_RC_COMPILER $H-windres)
set(CMAKE_FIND_ROOT_PATH /usr/$H $P)
set(CMAKE_FIND_ROOT_PATH_MODE_PROGRAM NEVER)
set(CMAKE_FIND_ROOT_PATH_MODE_LIBRARY ONLY)
set(CMAKE_FIND_ROOT_PATH_MODE_INCLUDE ONLY)
set(CMAKE_FIND_ROOT_PATH_MODE_PACKAGE ONLY)
E
cm() { cmake -S "$1" -B "b-$1" -G Ninja -DCMAKE_TOOLCHAIN_FILE=$W/tc.cmake -DCMAKE_BUILD_TYPE=Release \
  -DCMAKE_INSTALL_PREFIX=$P -DBUILD_SHARED_LIBS=OFF -DBUILD_TESTING=OFF "${@:2}" >/dev/null
  cmake --build "b-$1" -j$J >/dev/null && cmake --install "b-$1" >/dev/null; }
[ -f $P/lib/libz.a ] || { cm zlib -DZLIB_BUILD_EXAMPLES=OFF; for f in $P/lib/libzlibstatic.a $P/lib/libzlib.a; do [ -f $f ] && cp $f $P/lib/libz.a; done; true; }
[ -f $P/lib/libbrotlienc.a ] || cm brotli -DBROTLI_DISABLE_TESTS=ON
[ -f $P/lib/libhwy.a ] || cm highway -DHWY_ENABLE_TESTS=OFF -DHWY_ENABLE_EXAMPLES=OFF -DHWY_ENABLE_CONTRIB=OFF
[ -f $P/lib/libjxl.a ] || cm libjxl -DJPEGXL_FORCE_SYSTEM_BROTLI=ON -DJPEGXL_FORCE_SYSTEM_HWY=ON \
  -DJPEGXL_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_BENCHMARK=OFF -DJPEGXL_ENABLE_EXAMPLES=OFF -DJPEGXL_ENABLE_MANPAGES=OFF \
  -DJPEGXL_ENABLE_SJPEG=OFF -DJPEGXL_ENABLE_OPENEXR=OFF -DJPEGXL_ENABLE_JPEGLI=OFF -DJPEGXL_ENABLE_DOXYGEN=OFF \
  -DJPEGXL_ENABLE_JNI=OFF -DJPEGXL_ENABLE_PLUGINS=OFF -DJPEGXL_ENABLE_TRANSCODE_JPEG=OFF -DJPEGXL_ENABLE_SKCMS=ON
if [ ! -f $P/lib/libx264.a ]; then
  (cd x264 && ./configure -q --host=$H --cross-prefix=$H- --prefix=$P --enable-static --disable-cli \
    --disable-opencl --disable-lavf --disable-swscale --disable-ffms --disable-gpac --disable-lsmash >/dev/null 2>&1 || \
    ./configure --host=$H --cross-prefix=$H- --prefix=$P --enable-static --disable-cli --disable-opencl \
    --disable-lavf --disable-swscale --disable-ffms --disable-gpac --disable-lsmash
   make -s -j$J >/dev/null && make -s install >/dev/null)
fi
X= XE=
if [ "$EXT" = ext ]; then X="--enable-zlib --extra-cflags=-I$P/include" XE=",tiff,targa"; fi
export PKG_CONFIG_LIBDIR=$P/lib/pkgconfig PKG_CONFIG_PATH=$P/lib/pkgconfig
cd ffmpeg
[ -f config.h ] || ./configure --prefix=$P --target-os=mingw32 --arch=x86_64 --cross-prefix=$H- --cc=$CC --cxx=$CXX \
  --pkg-config=pkg-config --pkg-config-flags=--static --extra-ldflags="-static -L$P/lib" --extra-libs="-lstdc++ -lpthread" \
  --enable-static --disable-shared --enable-gpl --enable-version3 --disable-autodetect --disable-everything \
  --disable-doc --disable-network --disable-debug --disable-ffplay --disable-ffprobe --enable-ffmpeg \
  --enable-libx264 --enable-libjxl --enable-w32threads $X \
  --enable-encoder=ffv1,libx264rgb,libjxl,rawvideo,png$XE \
  --enable-decoder=ffv1,h264,libjxl,rawvideo,png$XE \
  --enable-muxer=matroska,image2,image2pipe,rawvideo \
  --enable-demuxer=matroska,rawvideo,image2,image_png_pipe,image_jpegxl_pipe,image_tiff_pipe \
  --enable-parser=h264,png,jpegxl --enable-protocol=file,pipe \
  --enable-filter=scale,format,null,buffer,buffersink,copy >/dev/null
make -s -j$J >/dev/null
$H-strip -o "$OUT/ffmpeg.exe" ffmpeg.exe
cp COPYING.GPLv3 "$OUT/ffmpeg-LICENSE.txt"
ls -l "$OUT"
