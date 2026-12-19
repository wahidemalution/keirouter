import { copy, usePublicLanguage, Copy } from "../lib/portalCopy";
// Terms of service at `/ketentuan`, linked from the public footer. Static
// copy only; styling is scoped through `.landing-root` tokens like the other
// public pages. The Hosting 9router terms (/ketentuan#hosting) and the Paket
// Token terms (/ketentuan#paket-token) are parts of this page, so there is a
// single terms page.

import { useEffect } from "react";
import { PublicLayout, TELEGRAM_URL } from "../components/PublicLayout";
import { TkLabel } from "../components/tk/TkLabel";
import { TkPageHead } from "../components/tk/TkSection";
import { HOSTING_EFFECTIVE_DATE, HOSTING_SECTIONS, HOSTING_TERMS_VERSION, hostingTermLabel, type TermsSection } from "./hostingTerms";
import { TOKEN_EFFECTIVE_DATE, TOKEN_SECTIONS, TOKEN_TERMS_VERSION, tokenTermLabel } from "./tokenTerms";

const EFFECTIVE_DATE = "22 Oktober 2026";

const LINK = "text-[var(--link)] underline underline-offset-2 hover:opacity-80";

const SECTIONS: TermsSection[] = [
  {
    id: "penerimaan",
    title: "Penerimaan ketentuan",
    body: (
      <>
        <p>
          <Copy id={"Ketentuan ini mengatur penggunaan Tokenizer, termasuk situs, portal pengguna, dan API. Dengan membuat akun, memakai API key, atau mengisi saldo, Anda menyetujui ketentuan ini. Jika tidak setuju, jangan gunakan layanan."} en={"These terms govern your use of Tokenizer, including its website, user portal and API. By creating an account, using an API key or adding credit, you agree to these terms. If you do not agree, do not use the service."} /></p>
        <p><Copy id={"Anda menyatakan cakap secara hukum, atau mendapat izin dari pihak yang berwenang, untuk menerima ketentuan ini."} en={"You confirm that you have the legal capacity, or permission from an authorized party, to accept these terms."} /></p>
        <p>
          <Copy id={"Layanan Hosting 9router juga tunduk pada bagian"} en={"The 9router hosting service is also subject to the"} />{" "}
          <a href="#hosting" className={LINK}>Hosting 9router</a><Copy id={", dan Paket Token pada bagian"} en={", and token packages to the"} />{" "}
          <a href="#paket-token" className={LINK}><Copy id={"Paket Token"} en={"Token Packages"} /></a> <Copy id={"di halaman ini. Keduanya melengkapi ketentuan umum."} en={"section of this page. Both supplement the general terms."} /></p>
      </>
    ),
  },
  {
    id: "layanan",
    title: "Layanan",
    body: (
      <>
        <p>
          <Copy id={"Tokenizer adalah layanan untuk mengakses model AI dari berbagai penyedia pihak ketiga dengan satu API key. Key ini mendukung format API OpenAI dan Anthropic. Anda membayar sesuai jumlah token yang diproses, tanpa biaya bulanan."} en={"Tokenizer provides access to AI models from multiple third-party providers through a single API key. The key supports OpenAI and Anthropic API formats. You pay for the tokens processed, with no monthly fee."} /></p>
        <p>
          <Copy id={"Batas pemakaian dapat berubah. Model bisa berstatus habis jika tidak ada penyedia yang dapat melayaninya."} en={"Usage limits may change. A model may be marked unavailable if no provider can serve it."} /></p>
        <p>
          <Copy id={"Token yang sudah diproses penyedia tetap ditagih walaupun koneksi Anda terputus sebelum respons diterima, baik karena dibatalkan, kena timeout di sisi klien, maupun gangguan jaringan. Untuk permintaan non-streaming, model tetap menyelesaikan jawabannya dan seluruh tokennya ditagih. Untuk permintaan streaming, yang ditagih adalah token yang sudah dihasilkan sampai koneksi terputus. Untuk prompt besar atau jawaban panjang, kami sarankan memakai mode streaming ("} en={"Tokens already processed by a provider remain billable even if your connection ends before you receive the response, whether due to cancellation, a client-side timeout or a network interruption. For non-streaming requests, the model completes its response and all tokens are billed. For streaming requests, tokens generated up to the point of disconnection are billed. For large prompts or lengthy responses, we recommend using streaming mode ("} /><code className="font-mono text-[13px]">stream: true</code><Copy id={") agar koneksi tidak terputus karena timeout."} en={") to avoid connection timeouts."} /></p>
      </>
    ),
  },
  {
    id: "harga",
    title: "Harga dan pemilihan penyedia",
    body: (
      <>
        <p>
          <Copy id={"Harga tiap model mengikuti pasar dan dapat naik atau turun kapan saja, tergantung ketersediaan dan biaya dari penyedia. Halaman"} en={"Model prices follow the market and may increase or decrease at any time, depending on provider availability and costs. The"} />{" "}
          <a href="/model" className={LINK}><Copy id={"Model & harga"} en={"Models & pricing"} /></a> <Copy id={"menampilkan harga termurah dan harga maksimal saat halaman itu Anda buka. Saldo dipotong dengan harga yang berlaku saat permintaan diproses, jadi biaya satu permintaan bisa berbeda dari angka yang Anda lihat."} en={"page shows the lowest and maximum prices when you open it. Your balance is charged at the rate in effect when your request is processed, so the cost of a request may differ from the displayed rate."} /></p>
        <p>
          <Copy id={"Kami berupaya mengirim setiap permintaan ke penyedia termurah yang tersedia saat itu. Jika penyedia tersebut penuh atau gagal melayani, kami mengalihkan permintaan ke penyedia berikutnya, yang harganya bisa lebih tinggi."} en={"We aim to route each request to the lowest-priced provider available at the time. If that provider is at capacity or fails to serve the request, we route it to the next provider, which may charge a higher rate."} /></p>
        <p>
          <Copy id={"Untuk membatasi harga, Anda dapat mengatur diskon minimum per model di portal. Diskon dihitung dari harga resmi model. Jika tidak ada penyedia yang dapat memberi diskon sebesar itu, permintaan ditolak dan saldo tidak dipotong. Pengaturan ini hanya berlaku untuk model yang mendukungnya. Portal menandai model yang belum mendukung."} en={"To control pricing, you can set a minimum discount for each supported model in the portal. Discounts are calculated against the model's official price. If no provider meets your minimum discount, the request is rejected without deducting credit. The portal identifies models that do not yet support this setting."} /></p>
      </>
    ),
  },
  {
    id: "akun",
    title: "Akun dan API key",
    body: (
      <>
        <p>
          <Copy id={"API key bersifat rahasia. Semua permintaan yang memakai key Anda dianggap berasal dari Anda, dan biayanya dipotong dari saldo Anda. Jangan menaruh key di kode yang dapat dibaca publik."} en={"API keys are confidential. All requests made with your key are treated as your requests and charged against your balance. Do not include your key in publicly accessible code."} /></p>
        <p>
          <Copy id={"Jika key bocor, segera buat ulang (rotate) di portal. Kami tidak mengganti saldo yang terpakai sebelum key diganti."} en={"If your key is exposed, rotate it immediately in the portal. We do not reimburse credit used before the key was replaced."} /></p>
      </>
    ),
  },
  {
    id: "saldo",
    title: "Saldo dan pembayaran",
    body: (
      <>
        <ul className="list-disc space-y-2 pl-5">
          <li><Copy id={"Saldo pay-as-you-go (PAYG) dalam USD."} en={"Pay-as-you-go (PAYG) credit is denominated in USD."} /></li>
          <li><Copy id={"Saldo diisi melalui portal dan dibayar dalam rupiah dengan QRIS, mulai Rp 10.000 hingga Rp 10.000.000 per transaksi."} en={"Credit is purchased through the portal and paid in Indonesian rupiah via QRIS, from IDR 10,000 to IDR 10,000,000 per transaction."} /></li>
          <li><Copy id={"Pembayaran dikonversi ke USD dengan kurs yang dikunci saat tagihan dibuat."} en={"Payments are converted to USD using the exchange rate locked in when the invoice is created."} /></li>
          <li><Copy id={"Tagihan QRIS berlaku 24 jam. Tagihan yang lewat batas waktu batal dengan sendirinya tanpa biaya."} en={"QRIS invoices remain valid for 24 hours. Expired invoices are automatically cancelled without charge."} /></li>
          <li><Copy id={"Setiap permintaan memotong saldo sesuai harga model yang berlaku saat permintaan diproses."} en={"Each request deducts credit at the model price in effect when the request is processed."} /></li>
          <li><Copy id={"Saldo tidak memiliki masa berlaku selama akun Anda aktif."} en={"Credit does not expire while your account remains active."} /></li>
          <li><Copy id={"Saldo tidak dapat diuangkan, dipindahkan ke akun lain, atau dikembalikan (non-refundable)."} en={"Credit cannot be redeemed for cash, transferred to another account or refunded."} /></li>
        </ul>
        <p>
          <Copy id={"Pengecualian: jika Anda membayar dua kali untuk tagihan yang sama, atau pembayaran berhasil tetapi saldo tidak bertambah, hubungi kami melalui"} en={"Exception: if you pay the same invoice twice, or your payment succeeds but your balance is not updated, contact us via"} />{" "}
          <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={LINK}>Telegram</a> <Copy id={"dengan bukti pembayaran. Kami akan menambahkan saldo atau mengembalikan dana setelah pembayaran terverifikasi."} en={"with proof of payment. We will credit your balance or issue a refund once the payment is verified."} /></p>
      </>
    ),
  },
  {
    id: "bansos",
    title: "Bansos (akses gratis)",
    body: (
      <p>
        <Copy id={"Bansos adalah API key gratis yang dipakai bersama untuk mencoba layanan. Modelnya terbatas, kuotanya dibagi dengan pengguna lain, dan tidak ada jaminan ketersediaan. Kami dapat mengubah, membatasi, atau menonaktifkan Bansos kapan saja. Key Bansos dilarang dijual kembali atau dibagikan sebagai produk berbayar."} en={"Bansos is a shared, free API key for trying the service. Available models are limited, quotas are shared with other users, and availability is not guaranteed. We may change, restrict or disable Bansos at any time. Bansos keys may not be resold or distributed as a paid product."} /></p>
    ),
  },
  {
    id: "larangan",
    title: "Penggunaan yang dilarang",
    body: (
      <>
        <p><Copy id={"Anda tidak boleh memakai Tokenizer untuk:"} en={"You must not use Tokenizer to:"} /></p>
        <ul className="list-disc space-y-2 pl-5">
          <li><Copy id={"Kegiatan yang melanggar hukum Republik Indonesia atau hukum yang berlaku bagi Anda."} en={"Engage in activities that violate the laws of the Republic of Indonesia or laws applicable to you."} /></li>
          <li><Copy id={"Membuat atau menyebarkan konten seksual yang melibatkan anak, dalam bentuk apa pun."} en={"Create or distribute sexual content involving children, in any form."} /></li>
          <li><Copy id={"Membuat malware, melakukan peretasan tanpa izin, penipuan, phishing, atau spam."} en={"Create malware, engage in unauthorized hacking, fraud, phishing or spam."} /></li>
          <li><Copy id={"Menyebarkan disinformasi, menyamar sebagai orang lain, atau melecehkan dan mengancam pihak tertentu."} en={"Spread disinformation, impersonate others, or harass or threaten any party."} /></li>
          <li><Copy id={"Melanggar hak kekayaan intelektual atau privasi orang lain."} en={"Infringe another person's intellectual property or privacy rights."} /></li>
          <li><Copy id={"Menjual kembali akses atau saldo tanpa persetujuan tertulis dari kami."} en={"Resell access or credit without our written consent."} /></li>
          <li><Copy id={"Membuat banyak akun untuk mengambil kuota gratis, atau mengakali batas pemakaian dan sistem penagihan."} en={"Create multiple accounts to obtain free quotas, or circumvent usage limits or billing systems."} /></li>
          <li><Copy id={"Mengganggu, membebani secara sengaja, atau mencoba membobol infrastruktur Tokenizer."} en={"Disrupt, deliberately overload or attempt to compromise Tokenizer's infrastructure."} /></li>
        </ul>
        <p><Copy id={"Permintaan Anda juga tunduk pada kebijakan penggunaan penyedia model yang memprosesnya."} en={"Your requests are also subject to the usage policies of the model provider that processes them."} /></p>
      </>
    ),
  },
  {
    id: "konten",
    title: "Konten dan hasil AI",
    body: (
      <>
        <p>
          <Copy id={"Isi yang Anda kirim dan hasil yang Anda terima tetap menjadi milik Anda, sepanjang diizinkan oleh penyedia model. Anda bertanggung jawab atas isi yang Anda kirim dan cara Anda memakai hasilnya."} en={"The content you submit and the output you receive remain yours to the extent permitted by the model provider. You are responsible for what you submit and how you use the output."} /></p>
        <p>
          <Copy id={"Hasil AI bisa keliru, tidak lengkap, atau usang. Periksa hasilnya sebelum dipakai, terutama untuk keputusan medis, hukum, keuangan, atau keselamatan."} en={"AI output may be incorrect, incomplete or outdated. Verify the output before relying on it, particularly for medical, legal, financial or safety-related decisions."} /></p>
      </>
    ),
  },
  {
    id: "privasi",
    title: "Data dan privasi",
    body: (
      <>
        <p>
          <Copy id={"Tokenizer tidak menyimpan isi prompt maupun respons model. Permintaan Anda diteruskan langsung ke penyedia model untuk diproses, lalu hasilnya dikembalikan kepada Anda."} en={"Tokenizer does not store the contents of prompts or model responses. Your requests are forwarded directly to model providers for processing, and the results are returned to you."} /></p>
        <p>
          <Copy id={"Yang kami catat hanya data teknis untuk penagihan dan pemantauan layanan: model yang dipakai, jumlah token, biaya, waktu, dan status permintaan. Penyedia model pihak ketiga tunduk pada kebijakan privasinya masing-masing."} en={"We record only technical data for billing and service monitoring: the model used, token counts, cost, time and request status. Third-party model providers are subject to their respective privacy policies."} /></p>
        <p><Copy id={"Kami memproses data pribadi sesuai Undang-Undang Nomor 27 Tahun 2022 tentang Pelindungan Data Pribadi."} en={"We process personal data in accordance with Indonesia's Law No. 27 of 2022 on Personal Data Protection."} /></p>
      </>
    ),
  },
  {
    id: "tanggung-jawab",
    title: "Ketersediaan dan batas tanggung jawab",
    body: (
      <>
        <p>
          <Copy id={"Layanan diberikan sebagaimana adanya, tanpa jaminan waktu aktif (SLA). Gangguan dapat terjadi karena pemeliharaan atau karena penyedia model sedang bermasalah."} en={"The service is provided as is, without an uptime guarantee (SLA). Interruptions may occur due to maintenance or issues with model providers."} /></p>
        <p>
          <Copy id={"Sejauh diizinkan hukum, Tokenizer tidak bertanggung jawab atas kerugian tidak langsung, kehilangan keuntungan, atau kehilangan data akibat penggunaan layanan. Total tanggung jawab kami paling banyak sebesar saldo yang Anda bayarkan dalam 30 hari sebelum kejadian."} en={"To the extent permitted by law, Tokenizer is not liable for indirect losses, lost profits or loss of data arising from use of the service. Our total liability is limited to the amount of credit you paid for during the 30 days preceding the event."} /></p>
      </>
    ),
  },
  {
    id: "penangguhan",
    title: "Penangguhan dan penghentian",
    body: (
      <p>
        <Copy id={"Kami dapat membatasi, menangguhkan, atau menutup akun dan API key yang melanggar ketentuan ini atau membahayakan layanan. Untuk pelanggaran berat, seperti penipuan pembayaran atau konten seksual yang melibatkan anak, saldo yang tersisa dapat hangus. Anda dapat berhenti memakai layanan kapan saja."} en={"We may restrict, suspend or close accounts and API keys that violate these terms or endanger the service. For serious violations, such as payment fraud or sexual content involving children, any remaining balance may be forfeited. You may stop using the service at any time."} /></p>
    ),
  },
  {
    id: "perubahan",
    title: "Perubahan ketentuan",
    body: (
      <p>
        <Copy id={"Kami dapat memperbarui ketentuan ini. Versi terbaru selalu ada di halaman ini dengan tanggal berlaku yang baru, dan perubahan penting kami umumkan di grup Telegram. Dengan tetap memakai layanan setelah perubahan berlaku, Anda menyetujui versi terbaru."} en={"We may update these terms. The latest version will always appear on this page with the new effective date, and we will announce significant changes in our Telegram group. Continued use of the service after changes take effect constitutes acceptance of the updated terms."} /></p>
    ),
  },
  {
    id: "kontak",
    title: "Hukum yang berlaku dan kontak",
    body: (
      <p>
        <Copy id={"Ketentuan ini tunduk pada hukum Republik Indonesia. Kami mengutamakan penyelesaian sengketa secara musyawarah. Pertanyaan dan laporan dapat dikirim melalui"} en={"These terms are governed by the laws of the Republic of Indonesia. We prioritize resolving disputes through mutual discussion. Questions and reports may be submitted through our"} />{" "}
        <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={LINK}><Copy id={"komunitas Telegram"} en={"Telegram community"} /></a>.
      </p>
    ),
  },
];

type TermsPart = { id: string; title: string; effective: string; version: string; sections: TermsSection[] };

// Product parts sit just before the closing sections, numbered after the
// general sections.
const PARTS: TermsPart[] = [
  { id: "hosting", title: "Hosting 9router", effective: HOSTING_EFFECTIVE_DATE, version: HOSTING_TERMS_VERSION, sections: HOSTING_SECTIONS },
  { id: "paket-token", title: "Paket Token", effective: TOKEN_EFFECTIVE_DATE, version: TOKEN_TERMS_VERSION, sections: TOKEN_SECTIONS },
];
const PARTS_AT = SECTIONS.findIndex((x) => x.id === "perubahan");
const BEFORE = SECTIONS.slice(0, PARTS_AT);
const AFTER = SECTIONS.slice(PARTS_AT);
const FIRST_PART_NO = BEFORE.length + 1;
const AFTER_NO = FIRST_PART_NO + PARTS.length;

function SectionBody({ s, no }: { s: TermsSection; no: string }) {
  usePublicLanguage();
  return (
    <section id={s.id} className="scroll-mt-[calc(var(--tk-header)+24px)]">
      <h2 className="tk-display text-[18px] text-[var(--ink)]">
        <span className="mr-2 font-mono text-[var(--muted)]">{no}.</span>
        {termsLabel(s.title)}
      </h2>
      <div className="mt-3 space-y-3 text-[15px] leading-relaxed text-[var(--muted)]">{s.body}</div>
    </section>
  );
}

function PartBody({ part, no }: { part: TermsPart; no: number }) {
  usePublicLanguage();
  return (
    <section id={part.id} className="-mx-4 scroll-mt-(--tk-header) space-y-8 border-y border-[var(--line)] bg-[var(--paper)] px-4 py-8 lg:-mx-8 lg:px-8">
      <header>
        <h2 className="tk-display text-[20px] text-[var(--ink)]">
          <span className="mr-2 font-mono text-[var(--muted)]">{no}.</span>
          {termsLabel(part.title)}
        </h2>
        <p className="mt-1.5 text-[13px] text-[var(--muted)]">
          {copy("Berlaku sejak ", "Effective from ")}{termsLabel(part.effective)} · <span className="font-mono">{copy("Versi ", "Version ")}{part.version}</span>
        </p>
      </header>
      {part.sections.map((s, i) => (
        <section key={s.id} id={s.id} className="scroll-mt-[calc(var(--tk-header)+24px)]">
          <h3 className="tk-display text-[16px] text-[var(--ink)]">
            <span className="mr-2 font-mono text-[var(--muted)]">
              {no}.{i + 1}
            </span>
            {termsLabel(s.title)}
          </h3>
          <div className="mt-2.5 space-y-3 text-[15px] leading-relaxed text-[var(--muted)]">{s.body}</div>
        </section>
      ))}
    </section>
  );
}

function TocLink({ id, no, title, nested }: { id: string; no: string; title: string; nested?: boolean }) {
  usePublicLanguage();
  return (
    <a href={`#${id}`} className="flex min-h-11 items-center gap-2 text-[var(--ink)] no-underline hover:underline active:text-[var(--green)] focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--green)] lg:min-h-8">
      <span className={`${nested ? "w-11" : "w-7"} shrink-0 font-mono text-[var(--muted)]`}>{no}</span>
      {termsLabel(title)}
    </a>
  );
}

export default function PublicTerms() {
  const language = usePublicLanguage();
  useEffect(() => {
    document.title = copy("Tokenizer - Ketentuan Layanan", "Tokenizer — Terms of Service");
  }, [language]);
  useEffect(() => {
    // Links like /ketentuan#hosting arrive after the SPA renders, so the
    // browser has not scrolled to the anchor yet.
    let id = "";
    try {
      id = decodeURIComponent(window.location.hash.slice(1));
    } catch {
      // A malformed hash such as "#%" names no section.
    }
    if (id) document.getElementById(id)?.scrollIntoView();
  }, []);

  return (
    <PublicLayout>
      <TkPageHead title={copy("Ketentuan Layanan", "Terms of Service")} aside={`${copy("Berlaku sejak", "Effective from")} ${termsLabel(EFFECTIVE_DATE)}`} />

      <div className="tk-row lg:grid lg:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
        <nav
          aria-label={copy("Daftar isi", "Table of contents")}
          className="px-4 pt-8 lg:sticky lg:top-(--tk-header) lg:max-h-[calc(100dvh-var(--tk-header))] lg:self-start lg:overflow-y-auto lg:px-6 lg:pb-8"
        >
          <TkLabel>{copy("daftar isi", "contents")}</TkLabel>
          <ol className="mt-2 text-[13px]">
            {BEFORE.map((s, i) => (
              <li key={s.id}>
                <TocLink id={s.id} no={`${i + 1}.`} title={termsLabel(s.title)} />
              </li>
            ))}
            {PARTS.map((part, p) => (
              <li key={part.id}>
                <TocLink id={part.id} no={`${FIRST_PART_NO + p}.`} title={termsLabel(part.title)} />
                <ol className="pl-3">
                  {part.sections.map((s, i) => (
                    <li key={s.id}>
                      <TocLink id={s.id} no={`${FIRST_PART_NO + p}.${i + 1}`} title={termsLabel(s.title)} nested />
                    </li>
                  ))}
                </ol>
              </li>
            ))}
            {AFTER.map((s, i) => (
              <li key={s.id}>
                <TocLink id={s.id} no={`${AFTER_NO + i}.`} title={termsLabel(s.title)} />
              </li>
            ))}
          </ol>
        </nav>

        <article className="space-y-10 px-4 py-8 lg:border-l lg:border-[var(--line)] lg:px-8">
          {BEFORE.map((s, i) => (
            <SectionBody key={s.id} s={s} no={String(i + 1)} />
          ))}

          {PARTS.map((part, p) => (
            <PartBody key={part.id} part={part} no={FIRST_PART_NO + p} />
          ))}

          {AFTER.map((s, i) => (
            <SectionBody key={s.id} s={s} no={String(AFTER_NO + i)} />
          ))}
        </article>
      </div>
    </PublicLayout>
  );
}

const moduleTranslations: Record<string, readonly [string, string]> = {
  "22 Oktober 2026": [
    "22 Oktober 2026",
    "22 October 2026"
  ],
  "Penerimaan ketentuan": [
    "Penerimaan ketentuan",
    "Acceptance of terms"
  ],
  "Layanan": [
    "Layanan",
    "Service"
  ],
  "Harga dan pemilihan penyedia": [
    "Harga dan pemilihan penyedia",
    "Pricing and provider selection"
  ],
  "Akun dan API key": [
    "Akun dan API key",
    "Accounts and API keys"
  ],
  "Saldo dan pembayaran": [
    "Saldo dan pembayaran",
    "Balance and payments"
  ],
  "Bansos (akses gratis)": [
    "Bansos (akses gratis)",
    "Bansos (free community access)"
  ],
  "Penggunaan yang dilarang": [
    "Penggunaan yang dilarang",
    "Prohibited use"
  ],
  "Konten dan hasil AI": [
    "Konten dan hasil AI",
    "Content and AI output"
  ],
  "Data dan privasi": [
    "Data dan privasi",
    "Data and privacy"
  ],
  "Ketersediaan dan batas tanggung jawab": [
    "Ketersediaan dan batas tanggung jawab",
    "Availability and limitation of liability"
  ],
  "Penangguhan dan penghentian": [
    "Penangguhan dan penghentian",
    "Suspension and termination"
  ],
  "Perubahan ketentuan": [
    "Perubahan ketentuan",
    "Changes to these terms"
  ],
  "Hukum yang berlaku dan kontak": [
    "Hukum yang berlaku dan kontak",
    "Governing law and contact"
  ],
  "Paket Token": [
    "Paket Token",
    "Token Packages"
  ]
};
const moduleCopy = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };

function termsLabel(value: string): string {
  return tokenTermLabel(hostingTermLabel(moduleCopy(value)));
}
