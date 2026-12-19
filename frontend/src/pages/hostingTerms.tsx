import { copy, Copy } from "../lib/portalCopy";
// Hosting 9router terms: the "Hosting 9router" part of the terms page at
// /ketentuan#hosting, which the portal checkout links to. Bump
// HOSTING_TERMS_VERSION together with hosting.TermsVersion in the backend
// whenever this text changes materially.

import type { ReactNode } from "react";
import { TELEGRAM_URL } from "../components/PublicLayout";

export const HOSTING_EFFECTIVE_DATE = "17 Oktober 2026";
export const HOSTING_TERMS_VERSION = "2026-10-17";

const LINK = "text-[var(--link)] underline underline-offset-2 hover:opacity-80";

export type TermsSection = { id: string; title: string; body: ReactNode };

export const HOSTING_SECTIONS: TermsSection[] = [
  {
    id: "hosting-penerimaan",
    title: "Penerimaan ketentuan",
    body: (
      <>
        <p>
          <Copy id={"Bagian ini berlaku khusus untuk layanan Hosting 9router dan melengkapi ketentuan di atas. Jika ada yang berbeda, bagian ini yang berlaku untuk layanan hosting."} en={"This section applies specifically to the 9router hosting service and supplements the general terms above. In the event of a conflict, this section prevails for the hosting service."} /></p>
        <p>
          <Copy id={"Anda menyetujui bagian ini dengan mencentang kotak persetujuan saat memesan atau memperpanjang. Setiap pesanan dan perpanjangan mencatat versi ketentuan yang Anda setujui beserta waktunya."} en={"You agree to this section by checking the consent box when placing an order or renewing. Each order and renewal records the version of the terms you accepted and when you accepted them."} /></p>
      </>
    ),
  },
  {
    id: "hosting-layanan",
    title: "Layanan",
    body: (
      <>
        <p>
          <Copy id={"Setiap pesanan mendapat satu container 9router yang berjalan di server kami, dengan subdomain HTTPS acak milik Anda sendiri."} en={"Each order provides one 9router container running on our servers, with its own randomly assigned HTTPS subdomain."} /></p>
        <p>
          <Copy id={"9router adalah perangkat lunak open-source buatan pihak ketiga. Kami hanya menyediakan tempat untuk menjalankannya dan tidak berafiliasi dengan pengembangnya. Kami tidak memberikan dukungan untuk konfigurasi, fitur, atau perilaku 9router itu sendiri."} en={"9router is third-party open-source software. We only provide the hosting environment and are not affiliated with its developers. We do not provide support for 9router's configuration, features or behavior."} /></p>
      </>
    ),
  },
  {
    id: "hosting-aktivasi",
    title: "Aktivasi",
    body: (
      <>
        <p>
          <Copy id={"Instance dibuat manual oleh admin setelah pembayaran berhasil, paling lambat 1x24 jam pada hari kerja. Masa aktif 30 hari mulai dihitung saat instance aktif, bukan saat pembayaran."} en={"An administrator manually provisions your instance after successful payment, within 24 hours on business days. The 30-day validity period begins on activation, not payment."} /></p>
        <p>
          <Copy id={"Instance memakai image 9router-go dari"} en={"The instance uses the 9router-go image from"} />{" "}
          <a href="https://github.com/luqman-v1/9router-go" target="_blank" rel="noopener noreferrer" className={LINK}>
            github.com/luqman-v1/9router-go
          </a>
          <Copy id={". Versi yang dipasang kami pilih, dan dapat kami perbarui sewaktu-waktu."} en={". We choose the installed version and may update it at any time."} /></p>
      </>
    ),
  },
  {
    id: "hosting-tagihan",
    title: "Tagihan dan masa aktif",
    body: (
      <ul className="list-disc space-y-2 pl-5">
        <li><Copy id={"Harga berlaku per 30 hari dan ditampilkan di portal sebelum Anda membayar."} en={"Prices cover 30 days and are displayed in the portal before payment."} /></li>
        <li><Copy id={"Pembayaran dilakukan di muka melalui portal."} en={"Payment is made in advance through the portal."} /></li>
        <li><Copy id={"Perpanjangan menambah 30 hari dihitung dari tanggal berakhir yang sedang berjalan."} en={"Renewal adds 30 days from the current expiry date."} /></li>
        <li><Copy id={"Tidak ada perpanjangan otomatis. Anda perlu memperpanjang sendiri dari portal."} en={"There is no automatic renewal. You must renew manually through the portal."} /></li>
      </ul>
    ),
  },
  {
    id: "hosting-kedaluwarsa",
    title: "Kedaluwarsa",
    body: (
      <p>
        <Copy id={"Setelah tanggal berakhir, ada masa tenggang 3 hari. Setelah itu instance dihentikan otomatis. Perpanjangan selama masa tenggang dihitung dari tanggal berakhir. Perpanjangan setelah instance dihentikan dihitung dari tanggal pembayaran, dan instance dinyalakan kembali otomatis selama datanya belum dihapus. Data instance dapat dihapus permanen 7 hari setelah tanggal berakhir, dan tidak dapat dipulihkan."} en={"After the expiry date, there is a three-day grace period. The instance then stops automatically. Renewals during the grace period run from the expiry date. Renewals after the instance is stopped run from the payment date, and the instance restarts automatically provided its data has not been deleted. Instance data may be permanently deleted seven days after expiry and cannot be recovered."} /></p>
    ),
  },
  {
    id: "hosting-pengembalian-dana",
    title: "Pengembalian dana",
    body: (
      <p>
        <Copy id={"Dana dikembalikan penuh hanya jika kami gagal mengaktifkan instance dalam 3x24 jam setelah pembayaran berhasil. Dana juga dikembalikan jika pembayaran kami terima untuk instance yang sudah dihapus. Setelah instance aktif, pembayaran tidak dapat dikembalikan, termasuk jika Anda berhenti memakainya sebelum masa aktif habis."} en={"A full refund is issued only if we fail to activate the instance within 72 hours of successful payment. A refund is also issued if we receive payment for an instance that has already been deleted. Once the instance is active, payment is non-refundable, including if you stop using it before the end of its validity period."} /></p>
    ),
  },
  {
    id: "hosting-tanggung-jawab-pengguna",
    title: "Tanggung jawab pengguna",
    body: (
      <>
        <p>
          <Copy id={"Setiap instance dibuat dengan password awal acak yang hanya dapat Anda lihat di portal. Segera ganti password tersebut setelah login pertama, dan jaga kerahasiaannya. Siapa pun yang memegang password dashboard 9router Anda dapat mengubah seluruh isi instance."} en={"Each instance is created with a random initial password visible only to you in the portal. Change it immediately after your first login and keep it confidential. Anyone holding your 9router dashboard password can modify the entire instance."} /></p>
        <p>
          <Copy id={"Anda bertanggung jawab penuh atas akun, kredensial, dan login OAuth penyedia AI yang Anda simpan di 9router, serta wajib mematuhi ketentuan masing-masing penyedia tersebut."} en={"You are fully responsible for the AI provider accounts, credentials and OAuth logins you store in 9router, and must comply with the respective provider terms."} /></p>
        <p><Copy id={"Anda tidak boleh memakai instance untuk:"} en={"You must not use the instance to:"} /></p>
        <ul className="list-disc space-y-2 pl-5">
          <li><Copy id={"Menjual kembali akses ke penyedia AI secara melanggar hukum atau ketentuan penyedia."} en={"Resell access to AI providers in violation of the law or the provider's terms."} /></li>
          <li><Copy id={"Mengirim spam atau menyalahgunakan layanan pihak lain."} en={"Send spam or abuse third-party services."} /></li>
          <li><Copy id={"Kegiatan lain yang melanggar hukum Republik Indonesia atau hukum yang berlaku bagi Anda."} en={"Engage in other activities that violate the laws of the Republic of Indonesia or laws applicable to you."} /></li>
        </ul>
      </>
    ),
  },
  {
    id: "hosting-data",
    title: "Data dan cadangan",
    body: (
      <p>
        <Copy id={"Kami tidak menjamin adanya cadangan (backup) data instance. Ekspor dan simpan konfigurasi 9router Anda sendiri secara berkala."} en={"We do not guarantee backups of instance data. Export and save your own 9router configuration regularly."} /></p>
    ),
  },
  {
    id: "hosting-ketersediaan",
    title: "Ketersediaan",
    body: (
      <p>
        <Copy id={"Layanan diberikan sebaik mungkin (best effort), tanpa jaminan waktu aktif (SLA). Pemeliharaan server dapat membuat container dimulai ulang."} en={"The service is provided on a best-effort basis, with no uptime guarantee (SLA). Server maintenance may cause containers to restart."} /></p>
    ),
  },
  {
    id: "hosting-penangguhan",
    title: "Penangguhan",
    body: (
      <p>
        <Copy id={"Kami dapat menghentikan instance yang melanggar ketentuan ini atau membebani server secara berlebihan, tanpa pengembalian dana."} en={"We may stop instances that violate these terms or place an excessive load on the server, without refund."} /></p>
    ),
  },
  {
    id: "hosting-batasan",
    title: "Batasan tanggung jawab",
    body: (
      <p>
        <Copy id={"Sejauh diizinkan hukum, Tokenizer tidak bertanggung jawab atas kerugian akibat akun penyedia AI yang diblokir, kebocoran kredensial di sisi Anda, maupun bug pada 9router."} en={"To the extent permitted by law, Tokenizer is not liable for losses resulting from blocked AI provider accounts, credential leaks on your side or bugs in 9router."} /></p>
    ),
  },
  {
    id: "hosting-perubahan",
    title: "Perubahan ketentuan",
    body: (
      <p>
        <Copy id={"Kami dapat memperbarui bagian ini. Versi baru berlaku untuk pesanan atau perpanjangan berikutnya, dan Anda akan diminta menyetujuinya lagi saat itu. Pertanyaan dapat dikirim melalui"} en={"We may update this section. A new version applies to future orders or renewals, and you will be asked to accept it again at that time. Questions may be submitted through our"} />{" "}
        <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={LINK}><Copy id={"komunitas Telegram"} en={"Telegram community"} /></a>.
      </p>
    ),
  },
];

const moduleTranslations: Record<string, readonly [string, string]> = {
  "17 Oktober 2026": [
    "17 Oktober 2026",
    "17 October 2026"
  ],
  "Penerimaan ketentuan": [
    "Penerimaan ketentuan",
    "Acceptance of terms"
  ],
  "Layanan": [
    "Layanan",
    "Service"
  ],
  "Aktivasi": [
    "Aktivasi",
    "Activation"
  ],
  "Tagihan dan masa aktif": [
    "Tagihan dan masa aktif",
    "Billing and validity"
  ],
  "Kedaluwarsa": [
    "Kedaluwarsa",
    "Expiry"
  ],
  "Pengembalian dana": [
    "Pengembalian dana",
    "Refunds"
  ],
  "Tanggung jawab pengguna": [
    "Tanggung jawab pengguna",
    "User responsibilities"
  ],
  "Data dan cadangan": [
    "Data dan cadangan",
    "Data and backups"
  ],
  "Ketersediaan": [
    "Ketersediaan",
    "Availability"
  ],
  "Penangguhan": [
    "Penangguhan",
    "Suspension"
  ],
  "Batasan tanggung jawab": [
    "Batasan tanggung jawab",
    "Limitation of liability"
  ],
  "Perubahan ketentuan": [
    "Perubahan ketentuan",
    "Changes to these terms"
  ]
};
export const hostingTermLabel = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };
