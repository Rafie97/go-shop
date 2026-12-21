// Writes a Y4M video of an EAN-13 barcode for Chrome's
// --use-file-for-fake-video-capture flag. No npm packages.
//
//   node make-barcode-y4m.js 4006381333931 barcode.y4m
'use strict';
const fs = require('fs');

const code = process.argv[2] || '4006381333931';
const out = process.argv[3] || 'barcode.y4m';
if (!/^\d{13}$/.test(code)) {
	console.error('usage: node make-barcode-y4m.js <13 digit EAN> <out.y4m>');
	process.exit(2);
}

const L = ['0001101', '0011001', '0010011', '0111101', '0100011', '0110001', '0101111', '0111011', '0110111', '0001011'];
const G = ['0100111', '0110011', '0011011', '0100001', '0011101', '0111001', '0000101', '0010001', '0001001', '0010111'];
const R = ['1110010', '1100110', '1101100', '1000010', '1011100', '1001110', '1010000', '1000100', '1001000', '1110100'];
const parity = ['LLLLLL', 'LLGLGG', 'LLGGLG', 'LLGGGL', 'LGLLGG', 'LGGLLG', 'LGGGLL', 'LGLGLG', 'LGLGGL', 'LGGLGL'];
const digits = code.split('').map(Number);

let sum = 0;
for (let i = 0; i < 12; i++) sum += digits[i] * (i % 2 === 0 ? 1 : 3);
if ((10 - (sum % 10)) % 10 !== digits[12]) {
	console.error('bad EAN-13 checksum');
	process.exit(2);
}

let bits = '101';
for (let i = 0; i < 6; i++) bits += (parity[digits[0]][i] === 'L' ? L : G)[digits[i + 1]];
bits += '01010';
for (let i = 0; i < 6; i++) bits += R[digits[i + 7]];
bits += '101';

const width = 640;
const height = 480;
const moduleWidth = 4;
const quiet = 11;
const total = (bits.length + 2 * quiet) * moduleWidth;
const x0 = Math.floor((width - total) / 2);
const y0 = 150;
const y1 = 330;

const luma = Buffer.alloc(width * height, 235); // white
for (let row = y0; row < y1; row++) {
	for (let i = 0; i < bits.length; i++) {
		if (bits[i] !== '1') continue;
		const start = x0 + (quiet + i) * moduleWidth;
		for (let dx = 0; dx < moduleWidth; dx++) luma[row * width + start + dx] = 16; // black
	}
}
const chroma = Buffer.alloc((width / 2) * (height / 2), 128);
const frame = Buffer.concat([Buffer.from('FRAME\n'), luma, chroma, chroma]);
const header = Buffer.from(`YUV4MPEG2 W${width} H${height} F10:1 Ip A1:1 C420mpeg2\n`);
fs.writeFileSync(out, Buffer.concat([header, frame, frame, frame, frame, frame]));
