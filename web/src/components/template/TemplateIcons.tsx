"use client";

import React from "react";

/**
 * Exact 31-symbol SVG sprite from hypercord-template.html.
 * Referenced across the workspace via <svg><use href="#icon-id" /></svg>.
 */
export function TemplateSvgDefs() {
  return (
    <svg className="defs" aria-hidden="true" xmlns="http://www.w3.org/2000/svg">
      <defs>
        <symbol id="home" viewBox="0 0 24 24"><path d="M3 11 12 4l9 7v9h-6v-6H9v6H3z" /></symbol>
        <symbol id="chat" viewBox="0 0 24 24"><path d="M21 11.5A8.5 8.5 0 0 1 8 19l-4 1 1-4a8.5 8.5 0 1 1 16-4.5Z" /></symbol>
        <symbol id="call-pip-grip-icon" viewBox="0 0 16 16"><path d="M5 3.5h.01M11 3.5h.01M5 8h.01M11 8h.01M5 12.5h.01M11 12.5h.01" strokeWidth="2.4" /></symbol>
        <symbol id="call-pip-icon" viewBox="0 0 24 24"><rect x="3" y="5" width="18" height="14" rx="2" /><rect x="12" y="11" width="6" height="5" rx="1" /></symbol>
        <symbol id="call-screen-icon" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2" /><path d="M12 16v4m-4 0h8" /></symbol>
        <symbol id="studio-x" viewBox="0 0 24 24"><path d="m6 6 12 12M18 6 6 18" /></symbol>
        <symbol id="studio-photo" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="3" /><circle cx="9" cy="9" r="1.5" /><path d="m4 17 5-4 3 2 4-5 5 5" /></symbol>
        <symbol id="folder" viewBox="0 0 24 24"><path d="M3 7a2 2 0 0 1 2-2h5l2 2h7a2 2 0 0 1 2 2v9H3z" /></symbol>
        <symbol id="check" viewBox="0 0 24 24"><rect x="4" y="5" width="16" height="16" rx="3" /><path d="m8 13 3 3 5-6M9 3v4m6-4v4" /></symbol>
        <symbol id="search" viewBox="0 0 24 24"><circle cx="10.5" cy="10.5" r="6.8" /><path d="m16 16 4 4" /></symbol>
        <symbol id="pane" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="16" rx="2" /><path d="M9 4v16" /></symbol>
        <symbol id="edit" viewBox="0 0 24 24"><path d="M12 5H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-7m1-8 2 2-10 10-3 1 1-3z" /></symbol>
        <symbol id="dots" viewBox="0 0 24 24"><path d="M5 12h.2m6.8 0h.2m6.8 0h.2" strokeWidth="2.6" /></symbol>
        <symbol id="phone" viewBox="0 0 24 24"><path d="M4 4 8 3l3 5-3 3a12 12 0 0 0 5 5l3-3 5 3-1 4c-9 3-19-7-16-16Z" /></symbol>
        <symbol id="clock" viewBox="0 0 24 24"><path d="M3 12a9 9 0 1 1 3 7m-3-7V6m0 6h6m3-5v5l3 2" /></symbol>
        <symbol id="tune" viewBox="0 0 24 24"><path d="M3 7h9m4 0h5M3 17h4m4 0h10" /><circle cx="14" cy="7" r="2" /><circle cx="9" cy="17" r="2" /></symbol>
        <symbol id="plus" viewBox="0 0 24 24"><path d="M12 4v16M4 12h16" /></symbol>
        <symbol id="mic" viewBox="0 0 24 24"><rect x="9" y="3" width="6" height="12" rx="3" /><path d="M6 12a6 6 0 0 0 12 0m-6 6v3m-3 0h6" /></symbol>
        <symbol id="up" viewBox="0 0 24 24"><path d="M12 20V4m-6 6 6-6 6 6" /></symbol>
        <symbol id="file" viewBox="0 0 24 24"><path d="M7 3h7l4 4v14H7zM14 3v5h4m-7 4h3m-3 4h3" /></symbol>
        <symbol id="down" viewBox="0 0 24 24"><path d="M12 3v12m-4-4 4 4 4-4m-9 8h10" /></symbol>
        <symbol id="brand" viewBox="0 0 24 24"><path d="M5 4v16M19 4v16M5 12h14" /><path d="M8 5h8m-8 14h8" opacity=".55" /></symbol>
        <symbol id="tiles" viewBox="0 0 24 24"><rect x="4" y="4" width="6" height="6" rx="1" /><rect x="14" y="4" width="6" height="6" rx="1" /><rect x="4" y="14" width="6" height="6" rx="1" /><rect x="14" y="14" width="6" height="6" rx="1" /></symbol>
        <symbol id="hash" viewBox="0 0 24 24"><path d="M5 9h15M4 15h15M10 4 7 20M17 4l-3 16" /></symbol>
        <symbol id="music" viewBox="0 0 24 24"><path d="M9 18V5l12-2v13M9 17c0 3-6 4-6 1s6-4 6-1m12-2c0 3-6 4-6 1s6-4 6-1" /></symbol>
        <symbol id="pin" viewBox="0 0 24 24"><path d="M8 3h8v3l-1 1v6l3 2v2H6v-2l3-2V7L8 6zm4 14v5" /></symbol>
        <symbol id="clip" viewBox="0 0 24 24"><path d="m8 13 6-6a2 2 0 0 1 3 3l-8 8a4 4 0 0 1-6-6l9-9a5 5 0 1 1 7 7l-8 8" /></symbol>
        <symbol id="smile" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9" /><path d="M8 14c2 4 6 4 8 0M9 9h.1m5.9 0h.1" /></symbol>
        <symbol id="bell" viewBox="0 0 24 24"><path d="M4 17h16l-2-3V9a6 6 0 0 0-12 0v5zm6 3a2 2 0 0 0 4 0" /></symbol>
        <symbol id="people" viewBox="0 0 24 24"><circle cx="9" cy="8" r="3" /><path d="M3 19v-2a5 5 0 0 1 5-5h2a5 5 0 0 1 5 5v2m1-14a3 3 0 0 1 0 6m2 2c2 0 4 2 4 4v2" /></symbol>
        <symbol id="puzzle" viewBox="0 0 24 24"><path d="M4 5h6a2.5 2.5 0 1 1 5 0h5v5a2.5 2.5 0 1 1 0 5v5h-5a2.5 2.5 0 1 0-5 0H4v-5a2.5 2.5 0 1 0 0-5Z" /></symbol>
        <symbol id="board" viewBox="0 0 24 24"><path d="M3 5h18v13H3zM8 21h8M12 18v3m-4-7 6-5m-2 0h2v2" /></symbol>
        <symbol id="video" viewBox="0 0 24 24"><rect x="3" y="6" width="12" height="12" rx="2" /><path d="m15 10 5-3v10l-5-3" /></symbol>
        <symbol id="activity" viewBox="0 0 24 24"><path d="M3 12h4l2.5-7 5 14 2.5-7H21" /></symbol>
        <symbol id="minus" viewBox="0 0 24 24"><path d="M5 12h14" /></symbol>
      </defs>
    </svg>
  );
}

export function TIcon({ id, className }: { id: string; className?: string }) {
  return (
    <svg aria-hidden="true" className={className}>
      <use href={`#${id}`} />
    </svg>
  );
}

export const WINTER_FLAKES: Array<Record<string, string>> = [
  { "--x": "90.3%", "--y": "35.7%", "--size": "1.37px", "--light": "0.44", "--drift": "8.2px", "--delay": "-7.7s", "--duration": "12.7s" },
  { "--x": "82.2%", "--y": "66.1%", "--size": "2.31px", "--light": "0.25", "--drift": "-18.8px", "--delay": "-3.1s", "--duration": "14.4s" },
  { "--x": "84.6%", "--y": "89.8%", "--size": "1.35px", "--light": "0.27", "--drift": "5.7px", "--delay": "-9.6s", "--duration": "11.7s" },
  { "--x": "20.0%", "--y": "66.1%", "--size": "1.36px", "--light": "0.29", "--drift": "2.2px", "--delay": "-6.0s", "--duration": "11.3s" },
  { "--x": "48.7%", "--y": "80.0%", "--size": "1.71px", "--light": "0.51", "--drift": "10.5px", "--delay": "-3.5s", "--duration": "12.6s" },
  { "--x": "77.2%", "--y": "75.2%", "--size": "2.47px", "--light": "0.43", "--drift": "-10.3px", "--delay": "-4.3s", "--duration": "12.2s" },
  { "--x": "16.2%", "--y": "87.4%", "--size": "2.41px", "--light": "0.39", "--drift": "-18.1px", "--delay": "-5.1s", "--duration": "14.3s" },
  { "--x": "39.6%", "--y": "98.3%", "--size": "2.05px", "--light": "0.68", "--drift": "4.3px", "--delay": "-2.7s", "--duration": "14.6s" },
  { "--x": "90.2%", "--y": "41.2%", "--size": "2.57px", "--light": "0.52", "--drift": "1.5px", "--delay": "-7.5s", "--duration": "10.8s" },
  { "--x": "62.7%", "--y": "72.1%", "--size": "2.61px", "--light": "0.27", "--drift": "-0.3px", "--delay": "-4.0s", "--duration": "13.4s" },
  { "--x": "8.3%", "--y": "45.6%", "--size": "1.63px", "--light": "0.63", "--drift": "-3.4px", "--delay": "-11.2s", "--duration": "11.5s" },
  { "--x": "91.1%", "--y": "13.1%", "--size": "1.31px", "--light": "0.74", "--drift": "17.0px", "--delay": "-10.9s", "--duration": "12.4s" },
  { "--x": "19.5%", "--y": "64.9%", "--size": "1.58px", "--light": "0.46", "--drift": "-18.4px", "--delay": "-10.9s", "--duration": "14.0s" },
  { "--x": "35.8%", "--y": "56.3%", "--size": "2.66px", "--light": "0.73", "--drift": "-5.8px", "--delay": "-2.4s", "--duration": "11.9s" },
  { "--x": "92.9%", "--y": "82.6%", "--size": "2.00px", "--light": "0.49", "--drift": "18.1px", "--delay": "-8.2s", "--duration": "11.6s" },
  { "--x": "55.5%", "--y": "80.7%", "--size": "2.54px", "--light": "0.69", "--drift": "-12.5px", "--delay": "-5.4s", "--duration": "14.2s" },
  { "--x": "97.0%", "--y": "51.4%", "--size": "2.01px", "--light": "0.69", "--drift": "-9.8px", "--delay": "-5.9s", "--duration": "11.7s" },
  { "--x": "20.6%", "--y": "29.3%", "--size": "1.87px", "--light": "0.25", "--drift": "-4.6px", "--delay": "-11.0s", "--duration": "12.0s" },
  { "--x": "56.0%", "--y": "14.7%", "--size": "2.77px", "--light": "0.55", "--drift": "14.1px", "--delay": "-5.7s", "--duration": "14.5s" },
  { "--x": "68.8%", "--y": "13.6%", "--size": "1.27px", "--light": "0.41", "--drift": "6.4px", "--delay": "-8.1s", "--duration": "9.5s" },
  { "--x": "41.5%", "--y": "58.5%", "--size": "1.83px", "--light": "0.65", "--drift": "7.1px", "--delay": "-1.7s", "--duration": "14.2s" },
  { "--x": "33.1%", "--y": "96.0%", "--size": "1.62px", "--light": "0.58", "--drift": "-17.3px", "--delay": "-7.5s", "--duration": "10.1s" },
  { "--x": "29.9%", "--y": "1.9%", "--size": "2.55px", "--light": "0.53", "--drift": "18.8px", "--delay": "-6.2s", "--duration": "12.7s" },
  { "--x": "14.3%", "--y": "71.8%", "--size": "1.94px", "--light": "0.40", "--drift": "-17.2px", "--delay": "-6.4s", "--duration": "9.5s" },
  { "--x": "16.0%", "--y": "92.7%", "--size": "2.48px", "--light": "0.25", "--drift": "7.2px", "--delay": "-8.4s", "--duration": "11.0s" },
  { "--x": "17.4%", "--y": "66.0%", "--size": "1.32px", "--light": "0.54", "--drift": "20.8px", "--delay": "-9.5s", "--duration": "12.7s" },
  { "--x": "78.9%", "--y": "28.5%", "--size": "2.80px", "--light": "0.27", "--drift": "-17.5px", "--delay": "-0.5s", "--duration": "8.8s" },
  { "--x": "50.9%", "--y": "33.3%", "--size": "1.99px", "--light": "0.32", "--drift": "-18.8px", "--delay": "-1.8s", "--duration": "11.4s" },
];

export const WINTER_CAP_PATH =
  "M0 8 L0 7 Q0 7.00 5.00 6.00 Q10 5.00 15.50 4.60 Q21 4.20 26.50 4.81 Q32 5.42 38.00 4.49 Q44 3.56 50.00 4.49 Q56 5.42 62.00 5.43 Q68 5.45 74.00 4.69 Q80 3.94 86.00 4.42 Q92 4.90 98.00 4.42 Q104 3.94 110.00 4.96 Q116 5.97 122.00 5.56 Q128 5.16 134.00 4.16 Q140 3.17 146.00 4.16 Q152 5.14 158.00 4.58 Q164 4.01 170.00 3.47 Q176 2.94 182.00 3.30 Q188 3.65 194.00 3.63 Q200 3.61 206.00 4.35 Q212 5.08 218.00 3.78 Q224 2.47 230.00 2.67 Q236 2.87 242.00 3.69 Q248 4.52 254.00 4.23 Q260 3.95 266.00 3.39 Q272 2.83 278.00 3.30 Q284 3.78 290.00 4.11 Q296 4.44 302.00 4.10 Q308 3.76 314.00 4.46 Q320 5.16 326.00 4.33 Q332 3.50 338.00 4.67 Q344 5.84 350.00 5.45 Q356 5.05 362.00 4.37 Q368 3.69 374.00 4.38 Q380 5.08 386.00 5.75 Q392 6.41 398.00 5.50 Q404 4.59 410.00 4.15 Q416 3.71 422.00 4.07 Q428 4.44 434.00 3.97 Q440 3.49 446.00 3.39 Q452 3.29 458.00 4.27 Q464 5.24 470.00 5.40 Q476 5.55 482.00 4.59 Q488 3.63 494.00 4.48 Q500 5.33 506.00 4.60 Q512 3.87 518.00 3.56 Q524 3.25 530.00 3.71 Q536 4.16 542.00 4.60 Q548 5.05 554.00 4.56 Q560 4.08 566.00 4.07 Q572 4.07 578.00 3.96 Q584 3.85 590.00 3.21 Q596 2.57 602.00 3.85 Q608 5.13 614.00 4.62 Q620 4.11 626.00 4.59 Q632 5.06 638.00 4.94 Q644 4.83 650.00 4.79 Q656 4.75 662.00 4.55 Q668 4.34 674.00 4.00 Q680 3.66 686.00 4.21 Q692 4.76 698.00 4.94 Q704 5.12 710.00 5.57 Q716 6.03 722.00 4.96 Q728 3.90 734.00 4.76 Q740 5.63 746.00 4.81 Q752 3.98 758.00 4.70 Q764 5.42 770.00 5.38 Q776 5.35 782.00 4.11 Q788 2.88 794.00 4.24 Q800 5.61 806.00 5.11 Q812 4.61 818.00 4.21 Q824 3.80 830.00 3.89 Q836 3.97 842.00 3.67 Q848 3.37 854.00 3.42 Q860 3.46 866.00 2.99 Q872 2.51 878.00 3.28 Q884 4.05 890.00 4.37 Q896 4.69 902.00 4.19 Q908 3.68 908.50 4.34 Q909 5.00 914.50 6.00 L920 7 V8 Z";
